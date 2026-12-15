package issue

import "context"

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
