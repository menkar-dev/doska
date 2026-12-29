package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
