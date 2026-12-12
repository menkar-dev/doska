package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreClosedTailsKeepsExistingAndSkipsDeleted(t *testing.T) {
	w := LegacyFirstBlin(t, true)
	// Существующая строка не меняется, даже если журнал говорит иное.
	MustExec(t, w.S.DB, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (?, ?, 99, 'waiting')`, w.Sp.ID, w.Tail[3])
	if n := w.Run(t); n != 6 {
		t.Fatalf("добавлено %d, ждали 6 (одна уже есть)", n)
	}
	if got := w.Members(t)[w.Tail[3]]; got != "99/waiting" {
		t.Fatalf("существующая строка изменена: %s", got)
	}
	// Удалённая задача: журнал ушёл вместе с ней, строки нет, миграция не падает.
	if _, ok := w.Members(t)[w.deleted]; ok {
		t.Fatal("для удалённой задачи появилась строка")
	}
}

// Миграция №30 в списке SQLite: база на версии 29 при открытии получает хвост сама.
func TestRestoreClosedTailsRunsAsMigration(t *testing.T) {
	if testBackendPG {
		SkipPG(t, "шаг Postgres — sprint_tails_pg_test.go")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	s, err := OpenFile(t, path, 7*24*time.Hour, filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	FreeStandardWorkflow(t, s)
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	w := legacyFirstBlinOn(t, s, false)
	MustExec(t, s.DB, `PRAGMA user_version = 29`)
	s.Close()
	s2, err := OpenFile(t, path, 7*24*time.Hour, filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	h, err := s2.SprintHistory(context.Background(), w.Sp.ID, HistFilter{})
	if err != nil || h.Sprint.Points != 334 || h.Sprint.DonePoints != 243 || h.Sprint.Done != 121 {
		t.Fatalf("после открытия: %v %+v", err, h.Sprint)
	}
	var v int
	if err := s2.DB.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("версия %d, %v", v, err)
	}
}
