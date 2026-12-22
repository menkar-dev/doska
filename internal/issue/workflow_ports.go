package issue

import "context"

import "github.com/menkar-dev/doska/internal/workflow"

// WorkflowReader — чтения процессов, на которых решают сценарии задач и спринтов.
type WorkflowReader interface {
	// Workflow — процесс по id; found == false — такого нет.
	Workflow(ctx context.Context, id int64) (w *workflow.Workflow, found bool, err error)
	DefaultWorkflowID(ctx context.Context) (int64, error)
	// ProjectWorkflowID — процесс проекта; found == false — проекта нет.
	ProjectWorkflowID(ctx context.Context, project string) (id int64, found bool, err error)
}

// WorkflowRepo — порт хранения процессов: запросы и сборка модели, без правил.
type WorkflowRepo interface {
	WorkflowReader
	// WorkflowIDs — все процессы: процесс по умолчанию первым, дальше по имени.
	WorkflowIDs(ctx context.Context) ([]int64, error)
	// StatusCounts — карточек в каждом статусе процесса: archived=false — в живых проектах, true — в архивных.
	StatusCounts(ctx context.Context, wid int64, archived bool) (map[string]int, error)
	// ProjectStatusCounts — карточек проекта в каждом статусе.
	ProjectStatusCounts(ctx context.Context, project string) (map[string]int, error)
	WorkflowNameTaken(ctx context.Context, name string, except int64) (bool, error)
	// ArchivedIn — карточки архивных проектов процесса wid в этих статусах.
	ArchivedIn(ctx context.Context, wid int64, statuses []string) ([]Ref, error)
	// MovableTasks — карточки статуса в области scope: из живых проектов, с scope.Archived — из всех.
	MovableTasks(ctx context.Context, status string, scope MoveScope) ([]MovableTask, error)
}

// WorkflowTx — репозиторий над единицей работы: чтения в ней видят её записи.
type WorkflowTx interface {
	WorkflowRepo
	InsertWorkflow(ctx context.Context, name string) (int64, error)
	// WriteStatuses переписывает статусы и переходы процесса: удалённые статусы к этому моменту уже без карточек.
	WriteStatuses(ctx context.Context, wid int64, ss []workflow.WStatus, tr []workflow.Transition) error
	// UpsertStatuses ставит новые статусы за пределами порядка, чтобы карточки было куда перевезти.
	UpsertStatuses(ctx context.Context, wid int64, ss []workflow.WStatus) error
	// RenameStatuses меняет ключи статусов по номерам (карточки, журнал и фильтры держат номер) и снимает переходы
	// процесса: ссылаются на ключ, их перепишет WriteStatuses.
	RenameStatuses(ctx context.Context, wid int64, ren []StatusRename) error
	RenameWorkflow(ctx context.Context, id int64, name string) error
	RemoveWorkflow(ctx context.Context, id int64) error
}

// MoveScope — какие карточки переезжают: все процесса или все проекта.
type MoveScope struct {
	Workflow int64
	Project  string
	Archived bool // вместе с карточками архивных проектов
}

// MovableTask — карточка к переезду и её прежняя метка закрытия (nil — не стояла).
type MovableTask struct {
	ID     int64
	DoneAt *string
}
