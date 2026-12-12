package store

import (
	"context"
	"testing"
	"time"
)

// HistWorld — закрытый «Спринт 1»: a и b сделаны, c не закончена и уехала в «Спринт 1 (continued)»,
// d отменена, x из другого проекта сделана. Проекты infra и other.
type HistWorld struct {
	S          *Store  `json:"-"`
	Sp         *Sprint `json:"-"`
	A, b, C, d int64   `json:"-"`
	x          int64
}

func HistSetup(t *testing.T) *HistWorld {
	t.Helper()
	s := NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	sp := MkSprint(t, s, "infra", "Спринт 1", 0)
	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "Спринт 1" }
	w := &HistWorld{S: s, Sp: sp}
	w.A = Mk(t, s, "Починить Кириллицу в поиске", in, WithPoints(5), func(n *NewTask) { n.Assignee = "alice" })
	w.b = Mk(t, s, "Вторая сделанная", in, WithPoints(3), func(n *NewTask) { n.Type = "bug" })
	w.C = Mk(t, s, "Хвост спринта", in, WithPoints(8))
	w.d = Mk(t, s, "Отменённая", in, WithPoints(2))
	w.x = Mk(t, s, "Чужой проект", func(n *NewTask) { n.Project = "other"; n.Sprint = "Спринт 1" }, WithPoints(1))
	if _, err := s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	day = day.AddDate(0, 0, 3)
	for _, id := range []int64{w.A, w.b, w.x} {
		SetStatus(t, s, id, "done")
	}
	SetStatus(t, s, w.d, "cancelled")
	if _, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "new", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return w
}

func HasID(rows []*HistRow, id int64) *HistRow {
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func MustSprintID(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.DB.QueryRow(`SELECT id FROM sprints WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
