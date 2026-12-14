package issue

import (
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Процесс на чтение. Репозиторий отдаёт модель как она лежит; правила — здесь: процесс задачи
// без проекта, отказ «нет такого», видимость проектов.

// WorkflowRepo — порт хранения процессов: запросы и сборка модели, без правил.
type WorkflowRepo interface {
	// Workflow — процесс по id; found == false — такого нет.
	Workflow(id int64) (w *workflow.Workflow, found bool, err error)
	DefaultWorkflowID() (int64, error)
	// ProjectWorkflowID — процесс проекта; found == false — проекта нет.
	ProjectWorkflowID(project string) (id int64, found bool, err error)
	// WorkflowIDs — все процессы: процесс по умолчанию первым, дальше по имени.
	WorkflowIDs() ([]int64, error)
	// StatusCounts — карточек в каждом статусе процесса: archived=false — в живых проектах, true — в архивных.
	StatusCounts(wid int64, archived bool) (map[string]int, error)
}

// LoadWorkflow — процесс с проектами; нет такого — NotFound.
func LoadWorkflow(r WorkflowRepo, id int64) (*workflow.Workflow, error) {
	w, found, err := r.Workflow(id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.workflow", id)
	}
	return w, nil
}

// WorkflowOf — процесс проекта; "" — задача без проекта живёт по процессу по умолчанию.
func WorkflowOf(r WorkflowRepo, project string) (*workflow.Workflow, error) {
	var id int64
	var err error
	if project == "" {
		id, err = r.DefaultWorkflowID()
	} else {
		var found bool
		id, found, err = r.ProjectWorkflowID(project)
		if err == nil && !found {
			return nil, i18n.NotFound("err.nf.project", project)
		}
	}
	if err != nil {
		return nil, err
	}
	return LoadWorkflow(r, id)
}

// Workflows — все процессы в порядке WorkflowIDs.
func Workflows(r WorkflowRepo) ([]*workflow.Workflow, error) {
	ids, err := r.WorkflowIDs()
	if err != nil {
		return nil, err
	}
	out := []*workflow.Workflow{}
	for _, id := range ids {
		w, err := LoadWorkflow(r, id)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// OnlyVisible оставляет в процессе проекты, которые читающий видит; all — видит все.
func OnlyVisible(w *workflow.Workflow, all bool, canSee func(project string) bool) *workflow.Workflow {
	if w == nil || all {
		return w
	}
	keep := []string{}
	for _, k := range w.Projects {
		if canSee(k) {
			keep = append(keep, k)
		}
	}
	w.Projects = keep
	return w
}
