package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Ревью раунда 616534f..819366d: S1 (BOARD-16), S2 и S3 (BOARD-15).

// S1: снять родителя из архивного проекта через PATCH parent нельзя — как и
// через DELETE …/links: снятие пишет событие и в прежнего родителя.
func TestUnparentFromArchivedProjectRefused(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "old", Author: "test"})))
	parent := mk(t, s, "родитель в старом", func(n *NewTask) { n.Project = "old" })
	child := mk(t, s, "задача в живом", func(n *NewTask) { n.Project = "infra" })
	if _, err := s.Update(ctx, child, Patch{Parent: ptr("#" + itoa(parent)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	must(t, errOnly(s.ArchiveProject(ctx, "old", true, "test")))
	before, _ := s.Get(ctx, parent)
	beforeLog := logText(t, s, parent)

	if err := s.Unlink(ctx, child, "subtask_of", parent, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("DELETE связи с архивным: %v", err)
	}
	_, err := s.Update(ctx, child, Patch{Parent: ptr(""), Author: "test"})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "в архиве") {
		t.Fatalf("PATCH parent=null при архивном родителе: %v", err)
	}
	after, _ := s.Get(ctx, parent)
	if after.UpdatedAt != before.UpdatedAt || logText(t, s, parent) != beforeLog {
		t.Fatal("в задачу архивного проекта записано событие")
	}
	if c, _ := s.Get(ctx, child); c.Parent != parent {
		t.Fatalf("родитель снят: %d", c.Parent)
	}
}

// S2: на базе, поднятой с v20, триггер истории не пускает стирание без «кем».
func TestMigration22PurgeTriggerOnV20DB(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	seed := func(t *testing.T, n int) (string, *sql.DB) {
		dir := t.TempDir()
		path := filepath.Join(dir, "v.db")
		db := migrateTo(t, path, n)
		mustExec(t, db, `INSERT INTO tasks(id, title, status, rank, created_at, updated_at) VALUES (1, 'x', 'todo', 'ia', 'x', 'x')`)
		mustExec(t, db, `INSERT INTO entries(id, task_id, kind, author, text, at) VALUES (1, 1, 'comment', 'a', 'новый', 'x')`)
		mustExec(t, db, `INSERT INTO entry_revisions(id, entry_id, text, author, at, action) VALUES (1, 1, 'секрет', 'a', 'x', 'edit')`)
		return path, db
	}
	purgeNoBy := `UPDATE entry_revisions SET text = '', purged_at = 'y' WHERE id = 1`

	// Так было на живой базе до №22: v21 со старым триггером стирание без
	// purged_by пропускал.
	_, db := seed(t, 21)
	if _, err := db.Exec(purgeNoBy); err != nil {
		t.Fatalf("v21: ждали дыру прежнего триггера, а отказ: %v", err)
	}
	db.Close()

	path, db := seed(t, 20)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(filepath.Dir(path), "backups"))
	if err != nil {
		t.Fatalf("миграция v20 → новейшая: %v", err)
	}
	defer s.Close()
	if _, err := s.db.Exec(purgeNoBy); err == nil || !strings.Contains(err.Error(), "стереть её навсегда может только владелец") {
		t.Fatalf("стирание без purged_by: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE entry_revisions SET text = '', purged_at = 'y', purged_by = '' WHERE id = 1`); err == nil {
		t.Fatal("стирание с пустым purged_by прошло")
	}
	if _, err := s.db.Exec(`UPDATE entry_revisions SET text = '', purged_at = 'y', purged_by = 'владелец' WHERE id = 1`); err != nil {
		t.Fatalf("законное стирание: %v", err)
	}
}

// S3: повторная загрузка того же содержимого не пишет файл заново, но
// освежает его время — уборка считает срок от него.
func TestRepublishTouchesExistingFile(t *testing.T) {
	s, srv := filesStore(t, 1<<20)
	id := mk(t, s, "x")
	body := []byte("одно и то же содержимое")
	upload(t, srv, id, "a.txt", body, "claude-a", 201)
	ents, err := os.ReadDir(s.Files.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var file string
	for _, e := range ents {
		if len(e.Name()) == 64 {
			file = filepath.Join(s.Files.Dir, e.Name())
		}
	}
	if file == "" {
		t.Fatal("файла содержимого нет")
	}
	old := time.Now().Add(-72 * time.Hour)
	must(t, os.Chtimes(file, old, old))
	upload(t, srv, id, "b.txt", body, "claude-a", 201)
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(st.ModTime()) > time.Minute {
		t.Fatalf("время файла не освежено: %v", st.ModTime())
	}
	if n := filesIn(t, s.Files.Dir); n != 1 {
		t.Fatalf("одинаковое содержимое — один файл, а их %d", n)
	}
}
