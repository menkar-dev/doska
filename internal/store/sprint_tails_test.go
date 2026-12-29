package store

import (
	"testing"
)

func TestRestoreClosedTailsKeepsExistingAndSkipsDeleted(t *testing.T) {
	w := LegacyFirstBlin(t, true)
	MustExec(t, w.S.DB, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (?, ?, 99, 'waiting')`, w.Sp.ID, w.Tail[3])
	if n := w.Run(t); n != 6 {
		t.Fatalf("добавлено %d, ждали 6 (одна уже есть)", n)
	}
	if got := w.Members(t)[w.Tail[3]]; got != "99/waiting" {
		t.Fatalf("существующая строка изменена: %s", got)
	}
	if _, ok := w.Members(t)[w.deleted]; ok {
		t.Fatal("для удалённой задачи появилась строка")
	}
}
