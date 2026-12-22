package service

import (
	"context"
	"errors"
	"sort"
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
}

func (r *fakeWfRepo) Workflow(ctx context.Context, id int64) (*workflow.Workflow, bool, error) {
	w := r.byID[id]
	return w, w != nil, nil
}
func (r *fakeWfRepo) DefaultWorkflowID(ctx context.Context) (int64, error) { return r.def, nil }
func (r *fakeWfRepo) ProjectWorkflowID(ctx context.Context, p string) (int64, bool, error) {
	id, ok := r.projects[p]
	return id, ok, nil
}
func (r *fakeWfRepo) WorkflowIDs(ctx context.Context) ([]int64, error) {
	ids := []int64{}
	for id := range r.byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}
func (r *fakeWfRepo) StatusCounts(ctx context.Context, wid int64, archived bool) (map[string]int, error) {
	if archived {
		return map[string]int{"todo": 1}, nil
	}
	return map[string]int{"todo": 3}, nil
}
func (r *fakeWfRepo) ProjectStatusCounts(context.Context, string) (map[string]int, error) {
	return nil, nil
}
func (r *fakeWfRepo) WorkflowNameTaken(context.Context, string, int64) (bool, error) {
	return false, nil
}
func (r *fakeWfRepo) ArchivedIn(context.Context, int64, []string) ([]issue.Ref, error) {
	return nil, nil
}
func (r *fakeWfRepo) MovableTasks(context.Context, string, issue.MoveScope) ([]issue.MovableTask, error) {
	return nil, nil
}

// fakeUnits — единица работы, до которой дошла запись: считает вызовы Write и отказывает с errWrote.
type fakeUnits struct {
	issue.AdminRepo
	writes int
}

var errWrote = errors.New("write reached")

func (u *fakeUnits) Write(context.Context, func(issue.AdminTx) error) error {
	u.writes++
	return errWrote
}

type fakeAccess struct {
	admin   bool
	visible map[string]bool
}

func (a fakeAccess) IsAdmin(context.Context) bool            { return a.admin }
func (a fakeAccess) SeesAll(context.Context) bool            { return a.admin }
func (a fakeAccess) CanSee(_ context.Context, p string) bool { return a.visible[p] }
func (a fakeAccess) CanAnyAuthor(context.Context) bool       { return a.admin }
func (a fakeAccess) Scoped(context.Context) bool             { return true }

// Writer — администратор или читатель видимых проектов.
func (a fakeAccess) Writer(context.Context) *Principal {
	if a.admin {
		return &Principal{Admin: true}
	}
	roles := map[string]string{}
	for p, ok := range a.visible {
		if ok {
			roles[p] = issue.RoleViewer
		}
	}
	return &Principal{Roles: roles}
}
func (a fakeAccess) ViaUI(context.Context) bool { return a.admin }
func (a fakeAccess) CanAll(context.Context, string, []string) error {
	return issue.RequireAdmin(a.admin)
}

func newWfSvc(admin bool) (*WorkflowService, *fakeUnits) {
	r := &fakeWfRepo{
		byID: map[int64]*workflow.Workflow{
			1: {ID: 1, Name: "Standard", Default: true, Projects: []string{"a", "b"}},
			2: {ID: 2, Name: "Alt"},
		},
		projects: map[string]int64{"a": 1, "b": 1},
		def:      1,
	}
	u := &fakeUnits{}
	return NewWorkflowService(r, u, fakeAccess{admin: admin, visible: map[string]bool{"b": true}}), u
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
	s, _ := newWfSvc(false)
	if v, err := s.Get(ctx, 1); err != nil || v.Counts != nil || v.ArchivedCounts != nil {
		t.Errorf("не-админу счётчиков нет: %+v, %v", v, err)
	}
	a, _ := newWfSvc(true)
	if v, err := a.Get(ctx, 1); err != nil || v.Counts["todo"] != 3 || v.ArchivedCounts["todo"] != 1 {
		t.Errorf("админу счётчики живые и архивные: %+v, %v", v, err)
	}
}

func validInput() WorkflowInputDTO {
	return WorkflowInputDTO{Name: "New", Author: "t", Statuses: []StatusDTO{{Key: "todo", Label: "To Do", Category: "backlog"}}}
}

func TestWorkflowServiceWritesRequireAdmin(t *testing.T) {
	ctx := context.Background()
	s, u := newWfSvc(false)
	_, err1 := s.Create(ctx, validInput())
	_, err2 := s.Save(ctx, 1, validInput())
	err3 := s.Delete(ctx, 2, "t")
	_, err4 := s.SetProject(ctx, "a", ProjectWorkflowInputDTO{WorkflowID: 2})
	for i, err := range []error{err1, err2, err3, err4} {
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("запись %d: не-админу отказ, а не %v", i, err)
		}
	}
	if u.writes != 0 {
		t.Errorf("до единицы работы отказ не дошёл бы: %d записей", u.writes)
	}
}

func TestWorkflowServiceWritesReachUnitOfWork(t *testing.T) {
	ctx := context.Background()
	s, u := newWfSvc(true)
	if _, err := s.Create(ctx, validInput()); !errors.Is(err, errWrote) {
		t.Errorf("создание идёт в транзакцию: %v", err)
	}
	if err := s.Delete(ctx, 2, "t"); !errors.Is(err, errWrote) {
		t.Errorf("удаление идёт в транзакцию: %v", err)
	}
	if u.writes != 2 {
		t.Errorf("записей: %d", u.writes)
	}
}

func TestWorkflowServiceDryRunPlans(t *testing.T) {
	ctx := context.Background()
	s, u := newWfSvc(true)
	in := validInput()
	in.DryRun = true
	p, err := s.Save(ctx, 1, in)
	if err != nil || p == nil || p.Applied || len(p.Changes) == 0 {
		t.Errorf("пробная правка — план без записи: %+v, %v", p, err)
	}
	p, err = s.SetProject(ctx, "a", ProjectWorkflowInputDTO{WorkflowID: 2, DryRun: true})
	if err != nil || p == nil || p.Applied || len(p.Changes) == 0 {
		t.Errorf("пробная смена процесса проекта: %+v, %v", p, err)
	}
	if u.writes != 0 {
		t.Errorf("пробный прогон не пишет: %d", u.writes)
	}
}
