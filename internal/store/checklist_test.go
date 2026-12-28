package store

import (
	"context"
	"testing"
)

func TestChecklistMigration27KeepsData(t *testing.T) {
	SkipPG(t, "user_version и файл — только SQLite")
	path := t.TempDir() + "/m.db"
	s, err := OpenFile(t, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "alpha", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	tk, err := s.Create(context.Background(), NewTask{Title: "Живая", Project: "alpha", Author: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DROP TRIGGER assignee_link_ins; DROP TRIGGER assignee_link_upd; DROP INDEX tasks_assignee_id; ALTER TABLE tasks DROP COLUMN assignee_id; DROP TABLE fields; DROP INDEX sessions_user; ALTER TABLE sessions DROP COLUMN user_id; DROP TABLE project_members; DROP TABLE users; ALTER TABLE tasks DROP COLUMN custom; PRAGMA user_version = 26`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = OpenFile(t, path, 0); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Get(context.Background(), tk.ID)
	if err != nil || got.Title != "Живая" || got.Custom != "{}" || got.Fields != nil {
		t.Fatalf("задача после миграции: %+v, %v", got, err)
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM fields WHERE type = 'checklist' AND config = '{"projects":{}}'`).Scan(&n)
	if n != 2 {
		t.Fatalf("посев fields: %d строк", n)
	}
}
