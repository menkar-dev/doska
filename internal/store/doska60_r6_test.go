package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// процесс с blocked, но без статуса active, не роняет запуск —
// задача из спринта уходит в бэклог и выходит из спринта, в аудит попадают
// ключи, а задача закрытого спринта не мешает.
func TestMigration25WorkflowWithoutActiveR6(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v24.db")
	db := MigrateTo(t, path, 24)
	MustExec(t, db, `INSERT INTO workflows(id, name, is_default, created_at, updated_at) VALUES (3, 'Простой', 0, 'x', 'x')`)
	MustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos, queue) VALUES
		(3, 'todo', 'Backlog', '#868e96', 'backlog', 0, 0), (3, 'blocked', 'Stuck', '#c0362c', 'waiting', 1, 0), (3, 'done', 'Done', '#2b8a3e', 'done', 2, 0)`)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq, archived_at) VALUES ('c', 'C', 3, 'x', 'PC', 10, NULL), ('z', 'Z', 3, 'x', 'PZ', 10, 'x')`)
	MustExec(t, db, `INSERT INTO sprints(id, name, state, created_at) VALUES (1, 'Sprint 1', 'active', 'x'), (2, 'Sprint 0', 'closed', 'x')`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, sprint) VALUES
		(1, 'в спринте', 'blocked', 'c', 'ia', 'x', 'x', 1, 1),
		(2, 'без спринта', 'blocked', 'c', 'ib', 'x', 'x', 2, NULL),
		(3, 'в закрытом', 'blocked', 'c', 'ic', 'x', 'x', 3, 2),
		(4, 'в архивном проекте', 'blocked', 'z', 'id', 'x', 'x', 1, NULL)`)
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция падает на процессе без active: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, id := range []int64{1, 2, 3, 4} {
		tk, err := s.Get(ctx, id)
		if err != nil || tk.Status != "todo" {
			t.Fatalf("задача #%d: %v %v", id, tk, err)
		}
		if id == 1 && tk.SprintID != nil {
			t.Errorf("задача из спринта осталась в спринте при процессе без active")
		}
	}
	if !LogHas(t, s, 1, "вынута из спринта") || LogHas(t, s, 2, "вынута из спринта") {
		t.Errorf("событие о выходе из спринта:\n%s\n%s", LogText(t, s, 1), LogText(t, s, 2))
	}
	var text string
	if err := s.DB.QueryRow(`SELECT text FROM audit WHERE author = 'миграция' AND subject = 'workflow:3'`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PC-1", "PC-2", "PZ-1", "blocked_by"} {
		if !strings.Contains(text, want) {
			t.Errorf("аудит без %q: %s", want, text)
		}
	}
}
