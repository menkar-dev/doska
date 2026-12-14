package service

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Сервис процессов на фейках портов: ни базы, ни store.

type fakeWfRepo struct {
	byID     map[int64]*workflow.Workflow
	projects map[string]int64
	def      int64
	counts   int // сколько раз звали StatusCounts
}

func (r *fakeWfRepo) Workflow(id int64) (*workflow.Workflow, bool, error) {
	w := r.byID[id]
	return w, w != nil, nil
}
func (r *fakeWfRepo) DefaultWorkflowID() (int64, error) { return r.def, nil }
func (r *fakeWfRepo) ProjectWorkflowID(p string) (int64, bool, error) {
	id, ok := r.projects[p]
	return id, ok, nil
}
func (r *fakeWfRepo) WorkflowIDs() ([]int64, error) { return []int64{1, 2}, nil }
func (r *fakeWfRepo) StatusCounts(int64, bool) (map[string]int, error) {
	r.counts++
	return map[string]int{"todo": 3}, nil
}
func (r *fakeWfRepo) ProjectStatusCounts(string) (map[string]int, error) { return nil, nil }
func (r *fakeWfRepo) WorkflowNameTaken(string, int64) (bool, error)      { return false, nil }
func (r *fakeWfRepo) ArchivedIn(int64, []string) ([]issue.Ref, error)    { return nil, nil }
func (r *fakeWfRepo) MovableTasks(string, issue.MoveScope) ([]issue.MovableTask, error) {
	return nil, nil
}

type fakeAccess struct {
	admin   bool
	visible map[string]bool
}

func (a fakeAccess) IsAdmin(context.Context) bool            { return a.admin }
func (a fakeAccess) CanSee(_ context.Context, p string) bool { return a.visible[p] }

func newWfSvc(admin bool) (*WorkflowService, *fakeWfRepo) {
	r := &fakeWfRepo{
		byID: map[int64]*workflow.Workflow{
			1: {ID: 1, Name: "Standard", Default: true, Projects: []string{"a", "b"}},
			2: {ID: 2, Name: "Alt"},
		},
		projects: map[string]int64{"a": 1, "b": 1},
		def:      1,
	}
	return NewWorkflowService(r, nil, fakeAccess{admin: admin, visible: map[string]bool{"b": true}}), r
}

func TestWorkflowServiceVisibility(t *testing.T) {
	ctx := context.Background()
	s, _ := newWfSvc(false)
	l, err := s.List(ctx)
	if err != nil || len(l) != 2 {
		t.Fatalf("список: %v, %v", l, err)
	}
	if got := l[0].Projects; len(got) != 1 || got[0] != "b" {
		t.Errorf("не-админ видит только свои проекты: %v", got)
	}
	a, _ := newWfSvc(true)
	if l, _ = a.List(ctx); len(l[0].Projects) != 2 {
		t.Errorf("админ видит все проекты: %v", l[0].Projects)
	}
}

func TestWorkflowServiceNotFound(t *testing.T) {
	s, _ := newWfSvc(true)
	if _, err := s.Get(context.Background(), 9); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет процесса — NotFound: %v", err)
	}
	if _, err := s.ForProject(context.Background(), "nope"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет проекта — NotFound: %v", err)
	}
}

func TestWorkflowServiceCountsOnlyForAdmin(t *testing.T) {
	ctx := context.Background()
	s, r := newWfSvc(false)
	v, err := s.Get(ctx, 1)
	if err != nil || v.Counts != nil || r.counts != 0 {
		t.Errorf("не-админу счётчиков нет: %v, %v, обращений %d", v, err, r.counts)
	}
	a, r := newWfSvc(true)
	v, err = a.Get(ctx, 1)
	if err != nil || v.Counts["todo"] != 3 || v.ArchivedCounts["todo"] != 3 || r.counts != 2 {
		t.Errorf("админу счётчики обычные и архивные: %v, %v", v, err)
	}
}
