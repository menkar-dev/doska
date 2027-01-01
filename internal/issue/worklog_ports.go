package issue

import "context"

type WorklogRepo interface {
	Worklog(ctx context.Context, id int64) (w *Worklog, found bool, err error)
	TaskWorklogs(ctx context.Context, task int64) ([]*Worklog, error)
}

// Writes the worklog table only.
type WorklogTx interface {
	WorklogRepo
	InsertWorklog(ctx context.Context, task int64, author string, minutes int, day, comment string, delta *int) (int64, error)
	DeleteWorklog(ctx context.Context, id int64) error
}

type WorkTask struct {
	Project  string
	Handle   string
	Archived bool
	// Explicit or from the estimate; Explicit is the explicit one only.
	Remaining *int
	Explicit  *int
}

type WorklogTaskOps interface {
	WorkTask(ctx context.Context, id int64) (WorkTask, error)
	// nil clears it; moves updated_at.
	SetRemaining(ctx context.Context, task int64, minutes *int) error
}

type WorklogUnit interface {
	Sink
	WorklogTaskOps
	WorklogTx() WorklogTx
}

type WorklogUnits interface {
	Write(ctx context.Context, fn func(WorklogUnit) error) error
}

type TaskProjects interface {
	ProjectOf(ctx context.Context, id int64) (project string, found bool, err error)
	Assignee(ctx context.Context, id int64) (name string, user int64, err error)
	AuthorID(ctx context.Context, id int64) (int64, error)
	ParentOf(ctx context.Context, id int64) (int64, error)
	TaskLabel(ctx context.Context, id int64) string
}

// Scoped false: reads are not filtered (token, internal call). A nil Writer means writes are unchecked.
type ProjectRights interface {
	Scoped(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	Writer(ctx context.Context) *Principal
}
