package store

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFailedMigrationDoesNotPileUpSnapshots(t *testing.T) {
	SkipPG(t, "снимки перед миграцией есть только у SQLite")
	dir := t.TempDir()
	path, backups := filepath.Join(dir, "board.db"), filepath.Join(dir, "backups")
	s, err := OpenFile(t, path, 0, backups)
	Must(t, err)
	Must(t, s.Close())

	all := migrations
	defer func() { migrations = all }()
	migrations = append(all[:len(all):len(all)], migration{sql: `SELECT * FROM no_such_table`})
	fail := func(times int) []string {
		t.Helper()
		for range times {
			time.Sleep(5 * time.Millisecond) // имя снимка — с миллисекундами
			if _, err := OpenFile(t, path, 0, backups); err == nil {
				t.Fatal("миграция должна падать")
			}
		}
		snaps, _ := filepath.Glob(filepath.Join(backups, "premigration-schema-v*.db"))
		return snaps
	}
	change := func(sum string) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		Must(t, err)
		defer db.Close()
		_, err = db.Exec(`INSERT INTO attachment_orphans(sha256, since) VALUES (?, '2026-01-01T00:00:00.000Z')`, strings.Repeat(sum, 64))
		Must(t, err)
	}
	first := fail(4)
	if len(first) != 1 {
		t.Fatalf("после 4 перезапусков: %v", first)
	}
	before, err := os.ReadFile(first[0])
	Must(t, err)

	change("a")
	if got := fail(3); len(got) != 2 {
		t.Fatalf("база изменилась — нужен новый снимок: %v", got)
	}
	change("b")
	got := fail(3)
	if len(got) != 2 || got[0] != first[0] {
		t.Fatalf("самый ранний и последний: %v", got)
	}
	if after, err := os.ReadFile(first[0]); err != nil || string(after) != string(before) {
		t.Fatalf("первый снимок тронут: %v", err)
	}
}

func TestInterruptedNewBoardStaysNew(t *testing.T) {
	SkipPG(t, "на Postgres — TestPgInterruptedNewBoardStaysNew")
	path := filepath.Join(t.TempDir(), "board.db")
	all := migrations
	defer func() { migrations = all }()
	migrations = append(all[:len(all):len(all)],
		migration{sql: `CREATE TRIGGER stop_fresh BEFORE UPDATE ON fields BEGIN SELECT RAISE(ABORT, 'stop'); END`})
	if _, err := OpenFile(t, path, 0); err == nil {
		t.Fatal("шаги новой доски должны упасть")
	}
	migrations = append(all[:len(all):len(all)], migration{sql: `SELECT 1`})
	s, err := OpenFile(t, path, 0)
	Must(t, err)
	defer s.Close()
	var shared, demo string
	Must(t, s.DB.QueryRow(`SELECT config FROM fields WHERE key = 'shared_default'`).Scan(&shared))
	Must(t, s.DB.QueryRow(`SELECT state FROM demo_state`).Scan(&demo))
	var marker int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'fresh_init'`).Scan(&marker))
	if shared != `"off"` || demo != "pending" || marker != 0 {
		t.Fatalf("shared_default=%s demo=%s метка=%d", shared, demo, marker)
	}
}

func TestSweepSparesFilesTheDatabaseCannotJudge(t *testing.T) {
	ctx := context.Background()
	s := NewTestStore(t)
	files, err := NewFiles(t.TempDir(), 1<<20, 24*time.Hour)
	Must(t, err)
	s.Files = files
	old := time.Now().Add(-30 * 24 * time.Hour)
	put := func(c string) string {
		t.Helper()
		p := filepath.Join(files.Dir, strings.Repeat(c, 64))
		Must(t, os.WriteFile(p, []byte(c), 0o600))
		Must(t, os.Chtimes(p, old, old))
		return p
	}
	sweep := func() int {
		t.Helper()
		n, err := s.GCFiles(ctx, time.Hour)
		Must(t, err)
		return n
	}
	a, b := put("a"), put("b")
	upload := filepath.Join(files.Dir, ".upload-1")
	Must(t, os.WriteFile(upload, nil, 0o600))
	Must(t, os.Chtimes(upload, old, old))
	if n := sweep(); n != 1 { // только брошенная загрузка
		t.Fatalf("пустая база: убрано %d", n)
	}
	for _, p := range []string{a, b} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("пустая база стёрла файл: %v", err)
		}
	}
	shot, err := os.ReadFile("../demo/double-booking.png")
	Must(t, err)
	// пустая доска ставит демо со своим вложением — оно ничего не говорит о чужих файлах
	_, err = s.Attach(ctx, Mk(t, s, "x"), "double-booking.png", "claude-a", bytes.NewReader(shot))
	Must(t, err)
	if n := sweep(); n != 0 {
		t.Fatalf("только демо: убрано %d", n)
	}
	// база помнит удалённый файл — значит, это та самая база
	_, err = s.DB.Exec(`INSERT INTO attachment_orphans(sha256, since) VALUES (?, ?)`, filepath.Base(a), old.UTC().Format(TimeLayout))
	Must(t, err)
	restore := func(at time.Time) {
		t.Helper()
		_, err := s.DB.Exec(`INSERT INTO launch_home(id, home, restored_at) VALUES (1, 'x', ?)
			ON CONFLICT (id) DO UPDATE SET restored_at = excluded.restored_at`, at.UTC().Format(TimeLayout))
		Must(t, err)
	}
	restore(time.Now())
	if n := sweep(); n != 0 {
		t.Fatalf("сразу после восстановления убрано %d", n)
	}
	restore(old)
	if n := sweep(); n != 1 { // b база не помнит: его срок идёт с этой встречи
		t.Fatalf("после срока хранения убрано %d", n)
	}
	if n := sweep(); n != 0 {
		t.Fatalf("файл, встреченный впервые, убран по времени файла: %d", n)
	}
	_, err = s.DB.Exec(`UPDATE attachment_orphans SET since = ? WHERE sha256 = ?`, old.UTC().Format(TimeLayout), filepath.Base(b))
	Must(t, err)
	if n := sweep(); n != 1 {
		t.Fatalf("после срока с первой встречи убрано %d", n)
	}
}

func TestRotationKeepsTheSnapshotJustTaken(t *testing.T) {
	SkipPG(t, "копии Postgres снимает pgbackup")
	ctx := context.Background()
	s := NewTestStore(t)
	b := NewBackups(s, t.TempDir(), 1)
	b.Now = func() time.Time { return time.Date(2030, 1, 2, 3, 0, 0, 0, time.Local) }
	_, err := b.Run(ctx)
	Must(t, err)
	b.Now = func() time.Time { return time.Date(2020, 1, 2, 3, 0, 0, 0, time.Local) }
	st, err := b.Run(ctx)
	Must(t, err)
	if _, err := os.Stat(filepath.Join(b.dir, st.File)); err != nil || st.Kept != 1 {
		t.Fatalf("только что снятый удалён (хранится %d): %v", st.Kept, err)
	}
}

func TestLeftoverSnapshotTempsRemoved(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "taskboard-20260101-000000.000.db.tmp")
	live := filepath.Join(dir, "premigration-cards-20260101-000000.000.db.tmp")
	for _, p := range []string{stale, live} {
		Must(t, os.WriteFile(p, nil, 0o600))
	}
	old := time.Now().Add(-2 * time.Hour)
	Must(t, os.Chtimes(stale, old, old))
	NewBackups(nil, dir, 1)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("остаток не убран: %v", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("идущая копия убрана: %v", err)
	}
}
