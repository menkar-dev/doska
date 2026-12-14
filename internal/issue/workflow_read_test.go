package issue

import (
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// wfRepo — хранение процессов в памяти: правила чтения проверяются без базы.
type wfRepo struct {
	byID     map[int64]*workflow.Workflow
	projects map[string]int64
	def      int64
}

func (r wfRepo) Workflow(id int64) (*workflow.Workflow, bool, error) {
	w := r.byID[id]
	return w, w != nil, nil
}
func (r wfRepo) DefaultWorkflowID() (int64, error) { return r.def, nil }
func (r wfRepo) ProjectWorkflowID(p string) (int64, bool, error) {
	id, ok := r.projects[p]
	return id, ok, nil
}
func (r wfRepo) WorkflowIDs() ([]int64, error)                      { return []int64{r.def, 2}, nil }
func (r wfRepo) StatusCounts(int64, bool) (map[string]int, error)   { return nil, nil }
func (r wfRepo) ProjectStatusCounts(string) (map[string]int, error) { return nil, nil }
func (r wfRepo) WorkflowNameTaken(string, int64) (bool, error)      { return false, nil }
func (r wfRepo) ArchivedIn(int64, []string) ([]Ref, error)          { return nil, nil }
func (r wfRepo) MovableTasks(string, MoveScope) ([]MovableTask, error) {
	return nil, nil
}

func TestWorkflowReadRules(t *testing.T) {
	std := &workflow.Workflow{ID: 1, Name: "Standard", Projects: []string{"a", "b"}}
	alt := &workflow.Workflow{ID: 2, Name: "Alt"}
	r := wfRepo{byID: map[int64]*workflow.Workflow{1: std, 2: alt}, projects: map[string]int64{"alt": 2}, def: 1}

	if w, err := WorkflowOf(r, ""); err != nil || w != std {
		t.Errorf("без проекта — процесс по умолчанию: %v, %v", w, err)
	}
	if w, err := WorkflowOf(r, "alt"); err != nil || w != alt {
		t.Errorf("процесс проекта: %v, %v", w, err)
	}
	if _, err := WorkflowOf(r, "nope"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("неизвестный проект — NotFound: %v", err)
	}
	if _, err := LoadWorkflow(r, 9); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет процесса — NotFound: %v", err)
	}
	if ws, err := Workflows(r); err != nil || len(ws) != 2 || ws[0] != std {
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
