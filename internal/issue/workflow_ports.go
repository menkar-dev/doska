package issue

import "context"

import "github.com/menkar-dev/doska/internal/workflow"

type WorkflowReader interface {
	Workflow(ctx context.Context, id int64) (w *workflow.Workflow, found bool, err error)
	DefaultWorkflowID(ctx context.Context) (int64, error)
	ProjectWorkflowID(ctx context.Context, project string) (id int64, found bool, err error)
}

type WorkflowRepo interface {
	WorkflowReader
	WorkflowIDs(ctx context.Context) ([]int64, error)
	// archived выбирает архивные проекты вместо живых.
	StatusCounts(ctx context.Context, wid int64, archived bool) (map[string]int, error)
	ProjectStatusCounts(ctx context.Context, project string) (map[string]int, error)
	WorkflowNameTaken(ctx context.Context, name string, except int64) (bool, error)
	// Только из архивных проектов.
	ArchivedIn(ctx context.Context, wid int64, statuses []string) ([]Ref, error)
	// projects in simple mode that go back to this workflow
	RememberedBy(ctx context.Context, wid int64) ([]string, error)
	// scope.Archived — из всех проектов, иначе только из живых.
	MovableTasks(ctx context.Context, status string, scope MoveScope) ([]MovableTask, error)
}

type WorkflowTx interface {
	WorkflowRepo
	InsertWorkflow(ctx context.Context, name string) (int64, error)
	// an empty workflow owned by the project, under a free name
	InsertPrivateWorkflow(ctx context.Context, project string) (int64, error)
	// the columns a new simple project starts with
	SimpleTemplate(full *workflow.Workflow) []workflow.WStatus
	// Удалённые статусы к этому моменту уже без карточек.
	WriteStatuses(ctx context.Context, wid int64, ss []workflow.WStatus, tr []workflow.Transition) error
	// За пределами порядка, чтобы карточки было куда перевезти.
	UpsertStatuses(ctx context.Context, wid int64, ss []workflow.WStatus) error
	// Карточки, журнал и фильтры держат номер. Переходы процесса снимает: они ссылаются на ключ, их перепишет WriteStatuses.
	RenameStatuses(ctx context.Context, wid int64, ren []StatusRename) error
	RenameWorkflow(ctx context.Context, id int64, name string) error
	RemoveWorkflow(ctx context.Context, id int64) error
}

type MoveScope struct {
	Workflow int64
	Project  string
	Archived bool
}

type MovableTask struct {
	ID     int64
	DoneAt *string
}
