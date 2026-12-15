package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// S1: снять родителя из архивного проекта через PATCH parent нельзя — как и
// через DELETE …/links: снятие пишет событие и в прежнего родителя.
func TestUnparentFromArchivedProjectRefused(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "old", Author: "test"})))
	parent := Mk(t, s, "родитель в старом", func(n *NewTask) { n.Project = "old" })
	child := Mk(t, s, "задача в живом", func(n *NewTask) { n.Project = "infra" })
	if _, err := s.Update(ctx, child, Patch{Parent: Ptr("#" + Itoa(parent)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	Must(t, ErrOnly(s.ArchiveProject(ctx, "old", true, "test")))
	before, _ := s.Get(ctx, parent)
	beforeLog := LogText(t, s, parent)

	if err := s.Unlink(ctx, child, "subtask_of", parent, "test"); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("DELETE связи с архивным: %v", err)
	}
	_, err := s.Update(ctx, child, Patch{Parent: Ptr(""), Author: "test"})
	if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("PATCH parent=null при архивном родителе: %v", err)
	}
	after, _ := s.Get(ctx, parent)
	if after.UpdatedAt != before.UpdatedAt || LogText(t, s, parent) != beforeLog {
		t.Fatal("в задачу архивного проекта записано событие")
	}
	if c, _ := s.Get(ctx, child); c.Parent != parent {
		t.Fatalf("родитель снят: %d", c.Parent)
	}
}

// S2: на базе, поднятой с v20, триггер истории не пускает стирание без «кем».
func TestMigration22PurgeTriggerOnV20DB(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	seed := func(t *testing.T, n int) (string, *sql.DB) {
		dir := t.TempDir()
		path := filepath.Join(dir, "v.db")
		db := MigrateTo(t, path, n)
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x')`)
		MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at) VALUES (1, 'x', 'todo', 'p', 'ia', 'x', 'x')`)
		MustExec(t, db, `INSERT INTO entries(id, task_id, kind, author, text, at) VALUES (1, 1, 'comment', 'a', 'новый', 'x')`)
		MustExec(t, db, `INSERT INTO entry_revisions(id, entry_id, text, author, at, action) VALUES (1, 1, 'секрет', 'a', 'x', 'edit')`)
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
	s, err := OpenFile(t, path, 0, filepath.Join(filepath.Dir(path), "backups"))
	if err != nil {
		t.Fatalf("миграция v20 → новейшая: %v", err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(purgeNoBy); err == nil || !strings.Contains(err.Error(), "стереть её навсегда может только владелец") {
		t.Fatalf("стирание без purged_by: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE entry_revisions SET text = '', purged_at = 'y', purged_by = '' WHERE id = 1`); err == nil {
		t.Fatal("стирание с пустым purged_by прошло")
	}
	if _, err := s.DB.Exec(`UPDATE entry_revisions SET text = '', purged_at = 'y', purged_by = 'владелец' WHERE id = 1`); err != nil {
		t.Fatalf("законное стирание: %v", err)
	}
}
