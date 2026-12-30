package issue

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

type wfRepo struct {
	byID     map[int64]*workflow.Workflow
	projects map[string]int64
	def      int64
}

func (r wfRepo) Workflow(ctx context.Context, id int64) (*workflow.Workflow, bool, error) {
	w := r.byID[id]
	return w, w != nil, nil
}
func (r wfRepo) DefaultWorkflowID(ctx context.Context) (int64, error) { return r.def, nil }
func (r wfRepo) ProjectWorkflowID(ctx context.Context, p string) (int64, bool, error) {
	id, ok := r.projects[p]
	return id, ok, nil
}
func (r wfRepo) WorkflowIDs(ctx context.Context) ([]int64, error)                    { return []int64{r.def, 2}, nil }
func (r wfRepo) StatusCounts(context.Context, int64, bool) (map[string]int, error)   { return nil, nil }
func (r wfRepo) ProjectStatusCounts(context.Context, string) (map[string]int, error) { return nil, nil }
func (r wfRepo) WorkflowNameTaken(context.Context, string, int64) (bool, error)      { return false, nil }
func (r wfRepo) ArchivedIn(context.Context, int64, []string) ([]Ref, error)          { return nil, nil }
func (r wfRepo) RememberedBy(context.Context, int64) ([]string, error)               { return nil, nil }
func (r wfRepo) MovableTasks(context.Context, string, MoveScope) ([]MovableTask, error) {
	return nil, nil
}

func TestWorkflowReadRules(t *testing.T) {
	std := &workflow.Workflow{ID: 1, Name: "Standard", Projects: []string{"a", "b"}}
	alt := &workflow.Workflow{ID: 2, Name: "Alt"}
	r := wfRepo{byID: map[int64]*workflow.Workflow{1: std, 2: alt}, projects: map[string]int64{"alt": 2}, def: 1}

	if w, err := WorkflowOf(context.Background(), r, ""); err != nil || w != std {
		t.Errorf("без проекта — процесс по умолчанию: %v, %v", w, err)
	}
	if w, err := WorkflowOf(context.Background(), r, "alt"); err != nil || w != alt {
		t.Errorf("процесс проекта: %v, %v", w, err)
	}
	if _, err := WorkflowOf(context.Background(), r, "nope"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("неизвестный проект — NotFound: %v", err)
	}
	if _, err := LoadWorkflow(context.Background(), r, 9); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет процесса — NotFound: %v", err)
	}
	if ws, err := Workflows(context.Background(), r); err != nil || len(ws) != 2 || ws[0] != std {
		t.Errorf("все процессы: %v, %v", ws, err)
	}
	src := &workflow.Workflow{Projects: []string{"a", "b"}}
	if w := OnlyVisible(src, false, func(k string) bool { return k == "b" }); len(w.Projects) != 1 || w.Projects[0] != "b" {
		t.Errorf("видимость: %v", w.Projects)
	}
	if len(src.Projects) != 2 {
		t.Errorf("исходная модель не меняется: %v", src.Projects)
	}
	if w := OnlyVisible(&workflow.Workflow{Projects: []string{"a", "b"}}, true, func(string) bool { return false }); len(w.Projects) != 2 {
		t.Errorf("администратор видит все: %v", w.Projects)
	}
}
