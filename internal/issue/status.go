package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

type Status struct {
	ID, WorkflowID              int64
	Key, Label, Color, Category string
	Pos                         int
	WIP                         *int
	WaitsOwner, Queue           bool
}

// A decorator may cache this; a workflow write resets the cache.
type Statuses interface {
	ByID(ctx context.Context, id int64) (s Status, found bool, err error)
	ByKey(ctx context.Context, workflowID int64, key string) (s Status, found bool, err error)
	OfProject(ctx context.Context, project string) ([]Status, error)
	OfWorkflow(ctx context.Context, workflowID int64) ([]Status, error)
	OfLiveProjects(ctx context.Context) ([]Status, error)
	All(ctx context.Context) ([]Status, error)
}

// The key resolves by the workflow of the task's project, so a row never gets a foreign one.
func StatusInProject(ctx context.Context, st Statuses, project, key string) (Status, error) {
	all, err := st.OfProject(ctx, project)
	if err != nil {
		return Status{}, err
	}
	if len(all) == 0 {
		return Status{}, i18n.NotFound("err.status.no_project", project)
	}
	for _, s := range all {
		if s.Key == key {
			return s, nil
		}
	}
	return Status{}, i18n.Invalid("err.status.not_in_project", key, project)
}
