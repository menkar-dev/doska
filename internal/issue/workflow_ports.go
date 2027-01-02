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
	// archived selects archived projects instead of live ones.
	StatusCounts(ctx context.Context, wid int64, archived bool) (map[string]int, error)
	ProjectStatusCounts(ctx context.Context, project string) (map[string]int, error)
	WorkflowNameTaken(ctx context.Context, name string, except int64) (bool, error)
	// From archived projects only.
	ArchivedIn(ctx context.Context, wid int64, statuses []string) ([]Ref, error)
	RememberedBy(ctx context.Context, wid int64) ([]string, error)
	// scope.Archived takes all projects, else live ones only.
	MovableTasks(ctx context.Context, status string, scope MoveScope) ([]MovableTask, error)
}

type WorkflowTx interface {
	WorkflowRepo
	InsertWorkflow(ctx context.Context, name string) (int64, error)
	InsertPrivateWorkflow(ctx context.Context, project string) (int64, error)
	SimpleTemplate(full *workflow.Workflow) []workflow.WStatus
	// Removed statuses hold no cards by now.
	WriteStatuses(ctx context.Context, wid int64, ss []workflow.WStatus, tr []workflow.Transition) error
	// Placed past the order, so cards have somewhere to move.
	UpsertStatuses(ctx context.Context, wid int64, ss []workflow.WStatus) error
	// Cards, log and filters keep the number. Drops the workflow's transitions, which refer to keys;
	// WriteStatuses writes them again.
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
