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

// Statuses — слой статусов: один путь от номера к статусу и от (процесс, ключ) к номеру. Процесс задачи — процесс её
// проекта. Реализация может быть закэширована декоратором: чтения чистые, кэш сбрасывается записью процесса.
type Statuses interface {
	ByID(ctx context.Context, id int64) (s Status, found bool, err error)
	ByKey(ctx context.Context, workflowID int64, key string) (s Status, found bool, err error)
	OfProject(ctx context.Context, project string) ([]Status, error)
	OfWorkflow(ctx context.Context, workflowID int64) ([]Status, error)
	OfLiveProjects(ctx context.Context) ([]Status, error)
	All(ctx context.Context) ([]Status, error)
}

// StatusInProject — статус процесса проекта по ключу: ключ из входа переводится в номер здесь, по процессу
// проекта задачи; чужого процесса у записи быть не может.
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
