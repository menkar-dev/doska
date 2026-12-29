package issue

import "context"

type WorklogRepo interface {
	Worklog(ctx context.Context, id int64) (w *Worklog, found bool, err error)
	TaskWorklogs(ctx context.Context, task int64) ([]*Worklog, error)
}

// Пишет только таблицу работ.
type WorklogTx interface {
	WorklogRepo
	InsertWorklog(ctx context.Context, task int64, author string, minutes int, day, comment string, delta *int) (int64, error)
	DeleteWorklog(ctx context.Context, id int64) error
}

type WorkTask struct {
	Project  string
	Handle   string
	Archived bool
	// Явный или от оценки; Explicit — только явный.
	Remaining *int
	Explicit  *int
}

type WorklogTaskOps interface {
	WorkTask(ctx context.Context, id int64) (WorkTask, error)
	// nil — снять; сдвигает updated_at.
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
	// The text and the linked user, 0 for none.
	Assignee(ctx context.Context, id int64) (name string, user int64, err error)
	// The account that created the issue, 0 for none.
	AuthorID(ctx context.Context, id int64) (int64, error)
	ParentOf(ctx context.Context, id int64) (int64, error)
	TaskLabel(ctx context.Context, id int64) string
}

// Scoped == false — чтения не фильтруются (токен, внутренний вызов); Writer == nil — записи не проверяются.
type ProjectRights interface {
	Scoped(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	Writer(ctx context.Context) *Principal
}
