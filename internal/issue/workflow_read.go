package issue

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Правила чтения процессов: процесс задачи без проекта, отказ «нет такого», видимость проектов.

// LoadWorkflow — процесс с проектами; нет такого — NotFound.
func LoadWorkflow(ctx context.Context, r WorkflowReader, id int64) (*workflow.Workflow, error) {
	w, found, err := r.Workflow(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.workflow", id)
	}
	return w, nil
}

// WorkflowOf — процесс проекта; "" — процесс по умолчанию (запрос без проекта); у задачи проект есть всегда.
func WorkflowOf(ctx context.Context, r WorkflowReader, project string) (*workflow.Workflow, error) {
	var id int64
	var err error
	if project == "" {
		id, err = r.DefaultWorkflowID(ctx)
	} else {
		var found bool
		id, found, err = r.ProjectWorkflowID(ctx, project)
		if err == nil && !found {
			return nil, i18n.NotFound("err.nf.project", project)
		}
	}
	if err != nil {
		return nil, err
	}
	return LoadWorkflow(ctx, r, id)
}

// Workflows — все процессы в порядке WorkflowIDs.
func Workflows(ctx context.Context, r WorkflowRepo) ([]*workflow.Workflow, error) {
	ids, err := r.WorkflowIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := []*workflow.Workflow{}
	for _, id := range ids {
		w, err := LoadWorkflow(ctx, r, id)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// OnlyVisible — копия процесса с проектами, которые читающий видит; all — видит все.
func OnlyVisible(w *workflow.Workflow, all bool, canSee func(project string) bool) *workflow.Workflow {
	if w == nil || all {
		return w
	}
	c := *w
	c.Projects = []string{}
	for _, k := range w.Projects {
		if canSee(k) {
			c.Projects = append(c.Projects, k)
		}
	}
	return &c
}
