package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

func NewTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	// Проекты — сущности: тестам хватает одного, «infra».
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func Mk(t *testing.T, s *Store, title string, opts ...func(*NewTask)) int64 {
	t.Helper()
	n := NewTask{Title: title, Author: "test"}
	for _, o := range opts {
		o(&n)
	}
	want := n.Status
	n.Status = ""
	task, err := s.Create(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	if want != "" && want != task.Status {
		if _, err := s.Update(context.Background(), task.ID, Patch{Status: &want, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	return task.ID
}

func WithPoints(p int) func(*NewTask) { return func(n *NewTask) { n.Points = &p } }

// WithStatus — задача в статусе st: заводится в бэклог (иначе нельзя) и
// переводится обычным переходом (см. mk).
func WithStatus(st string) func(*NewTask) { return func(n *NewTask) { n.Status = st } }

func SetStatus(t *testing.T, s *Store, id int64, st string) {
	t.Helper()
	if _, err := s.Update(context.Background(), id, Patch{Status: &st, Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

func LogText(t *testing.T, s *Store, id int64) string {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range d.Log {
		b.WriteString(e.Text + "\n")
	}
	return b.String()
}

func MustList(t *testing.T, s *Store, f Filter) []*Task {
	t.Helper()
	l, err := s.List(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// FreeStandardWorkflow — фикстура: «Standard» без переходов; тесты графа берут openMemSeeded.
func FreeStandardWorkflow(t testing.TB, s *Store) {
	t.Helper()
	if _, err := s.DB.Exec(`DELETE FROM workflow_transitions WHERE workflow_id = 1`); err != nil {
		t.Fatal(err)
	}
}
