package issue

import (
	"context"
	"errors"
)

// Status — статус процесса со своим номером. Номер не меняется при правке ключа, подписи и порядка; ключ —
// то, что видят снаружи (JSON, JQL).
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
	// ByID — статус по номеру; found == false — такого нет.
	ByID(ctx context.Context, id int64) (s Status, found bool, err error)
	// ByKey — статус процесса по ключу; found == false — в процессе такого ключа нет.
	ByKey(ctx context.Context, workflowID int64, key string) (s Status, found bool, err error)
	// OfProject — статусы процесса проекта в порядке процесса; нет проекта — пусто.
	OfProject(ctx context.Context, project string) ([]Status, error)
	// OfWorkflow — статусы процесса в его порядке.
	OfWorkflow(ctx context.Context, workflowID int64) ([]Status, error)
	// OfLiveProjects — статусы процессов неархивных проектов: по процессам, внутри — в порядке процесса.
	OfLiveProjects(ctx context.Context) ([]Status, error)
	// All — статусы всех процессов: по процессам, внутри — в порядке процесса.
	All(ctx context.Context) ([]Status, error)
}

// Отказы записи статуса: проекта нет или ключа нет в процессе проекта.
var (
	ErrNoProject       = errors.New("нет такого проекта")
	ErrNoProjectStatus = errors.New("нет такого статуса в процессе проекта")
)

// StatusInProject — статус процесса проекта по ключу: ключ из входа переводится в номер здесь, по процессу
// проекта задачи; чужого процесса у записи быть не может.
func StatusInProject(ctx context.Context, st Statuses, project, key string) (Status, error) {
	all, err := st.OfProject(ctx, project)
	if err != nil {
		return Status{}, err
	}
	if len(all) == 0 {
		return Status{}, ErrNoProject
	}
	for _, s := range all {
		if s.Key == key {
			return s, nil
		}
	}
	return Status{}, ErrNoProjectStatus
}
