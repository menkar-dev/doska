//go:build !prod

package store

import (
	"context"
	"database/sql"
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
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return s
}

// Тесты пакета не могут импортировать service: он зависит от store.
func (s *Store) Create(ctx context.Context, n NewTask) (*Task, error) {
	// Ключа у такой задачи нет, она называется #N.
	if n.Project == "" {
		n.Project = "plain"
		if _, err := s.CreateProject(ctx, ProjectInput{Key: "plain", Author: "test"}); err == nil {
			s.DB.ExecContext(ctx, `UPDATE projects SET prefix = NULL WHERE key = 'plain'`)
		}
	}
	id, warned, err := issue.Create(ctx, s.kitRepo(), n)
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

func (s *Store) Link(ctx context.Context, from int64, typ string, to int64, author string) error {
	_, err := s.LinkAdded(ctx, from, typ, to, author)
	return err
}

func (s *Store) Bulk(ctx context.Context, ids []int64, p Patch, category string) ([]*Task, error) {
	repo := s.kitRepo()
	if err := repo.CheckTargets(ctx, p); err != nil {
		return nil, err
	}
	out, err := issue.RunBatch(ctx, repo, issue.Batch{IDs: ids, Category: category, Ack: p.AckWarnings, Patch: func(*issue.State) Patch { return p }})
	if err != nil {
		return nil, err
	}
	res, err := s.Batched(ctx, ids, false, out)
	if err != nil {
		return nil, err
	}
	return res.Tasks, nil
}

func (s *Store) BulkEdit(ctx context.Context, in BulkInput) (*BulkResult, error) {
	out, err := issue.Bulk(ctx, s.kitRepo(), in)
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

// Заводится в бэклог (иначе нельзя) и переводится обычным переходом.
func WithStatus(st string) func(*NewTask) { return func(n *NewTask) { n.Status = st } }

// Мимо сервиса, без правил переходов.
func RawSetStatus(t *testing.T, db *sql.DB, id int64, key string) {
	t.Helper()
	MustExec(t, db, `UPDATE tasks SET status_id = (SELECT ws.id FROM projects p JOIN workflow_statuses ws
		ON ws.workflow_id = p.workflow_id AND ws.key = ? WHERE p.key = tasks.project) WHERE id = ?`, key, id)
}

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

// Тесты графа берут openMemSeeded.
func FreeStandardWorkflow(t testing.TB, s *Store) {
	ctx := context.Background()
	t.Helper()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM workflow_transitions WHERE workflow_id = 1`); err != nil {
		t.Fatal(err)
	}
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (*Task, error) {
	warned, err := issue.Update(ctx, s.kitRepo(), id, p, nil)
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

func (s *Store) UpdateWithBefore(ctx context.Context, id int64, p Patch) (before, after *Task, err error) {
	warned, err := issue.Update(ctx, s.kitRepo(), id, p, func(tx issue.Tx) error {
		b, err := tx.Snapshot(ctx, id)
		before = b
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

func (s *Store) kitRepo() issue.Repo {
	return issue.NewRepo(s.TaskUnits(), issue.TaskAccess{Tasks: s.taskRepo(), Rights: taskRights{}, Resolve: s.Resolve})
}

// «После» пробного прогона пришли из его транзакции.
func (s *Store) Batched(ctx context.Context, ids []int64, dry bool, out *issue.BatchOut) (*BulkResult, error) {
	tasks, err := issue.BatchedTasks(ctx, s.taskRepo(), ids, dry, out)
	if err != nil {
		return nil, err
	}
	return &BulkResult{DryRun: dry, Sprints: out.Sprints, Warnings: out.Warnings, Tasks: tasks, Count: len(tasks)}, nil
}
