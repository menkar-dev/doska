//go:build !prod

package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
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

// Create — создание для тестов хранилища: прод идёт через service.Create, а тесты пакета
// не могут его импортировать (service зависит от store).
func (s *Store) Create(ctx context.Context, n NewTask) (*Task, error) {
	id, warned, err := issue.Create(ctx, s.Issues(), n)
	if err != nil {
		return nil, err
	}
	t, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	t.Warnings = warned
	return t, nil
}

// Link для тестов: создаёт связь; прод идёт через service.Link.
func (s *Store) Link(ctx context.Context, from int64, typ string, to int64, author string) error {
	_, err := s.LinkAdded(ctx, from, typ, to, author)
	return err
}

// Bulk для тестов: одна правка на список задач; прод идёт через service.BulkEdit.
func (s *Store) Bulk(ctx context.Context, ids []int64, p Patch, category string) ([]*Task, error) {
	if err := s.checkPatchTargets(ctx, p); err != nil {
		return nil, err
	}
	out, err := issue.RunBatch(ctx, s.Issues(), issue.Batch{IDs: ids, Category: category, Ack: p.AckWarnings, Patch: func(*issue.State) Patch { return p }})
	if err != nil {
		return nil, err
	}
	res, err := s.Batched(ctx, ids, false, out)
	if err != nil {
		return nil, err
	}
	return res.Tasks, nil
}

// BulkEdit для тестов: массовая правка полей; прод идёт через service.BulkEdit.
func (s *Store) BulkEdit(ctx context.Context, in BulkInput) (*BulkResult, error) {
	out, err := issue.Bulk(ctx, s.Issues(), in)
	if err != nil {
		return nil, err
	}
	return s.Batched(ctx, in.IDs, in.DryRun, out)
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
	ctx := context.Background()
	t.Helper()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM workflow_transitions WHERE workflow_id = 1`); err != nil {
		t.Fatal(err)
	}
}

// Update для тестов: прод идёт через service.Update. Ошибка перечитывания после записи — ошибка вызова.
func (s *Store) Update(ctx context.Context, id int64, p Patch) (*Task, error) {
	warned, err := issue.Update(ctx, s.Issues(), id, p, nil)
	if err != nil {
		return nil, err
	}
	t, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	t.Warnings = warned
	return t, nil
}

// UpdateWithBefore для тестов: правка и задача «до», прочитанная в той же транзакции.
func (s *Store) UpdateWithBefore(ctx context.Context, id int64, p Patch) (before, after *Task, err error) {
	warned, err := issue.Update(ctx, s.Issues(), id, p, func(tx issue.Tx) error {
		b, err := tx.Snapshot(ctx, id)
		if err == nil {
			before = b.(*Task)
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if after, err = s.Get(ctx, id); err == nil {
		after.Warnings = warned
	} else {
		after, err = nil, nil
	}
	return before, after, nil
}
