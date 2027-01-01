package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Totals cover the issues visible to the principal of ctx; the repository does not fill DaysLeft.
type SprintRepo interface {
	SprintNames
	Sprint(ctx context.Context, id int64) (sp *Sprint, found bool, err error)
	Sprints(ctx context.Context, closed bool) ([]*Sprint, error)
	ClosedSprints(ctx context.Context) ([]*Sprint, error)
	ActiveSprint(ctx context.Context) (sp *Sprint, found bool, err error)
	// found is false if there is none.
	NextPlanned(ctx context.Context, except int64) (sp *Sprint, found bool, err error)
	SprintByName(ctx context.Context, name string) (id int64, found bool, err error)
	// openOnly: unclosed only, without archived projects.
	SprintTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)
	ArchivedSprintTasks(ctx context.Context, id int64) ([]Ref, error)
	// visibleOnly: only what the reader sees.
	NextMarked(ctx context.Context, visibleOnly bool) ([]Ref, error)
	SprintProjects(ctx context.Context, id int64) ([]string, error)
	BurndownPoints(ctx context.Context, id int64) ([]BurnPoint, error)
	// Without cancelled ones.
	BurndownTasks(ctx context.Context, id int64) ([]BurnTask, error)
	// sprint 0 means all; visible issues only.
	ClosedMembers(ctx context.Context, sprint int64) (map[int64][]HistMember, error)
	SprintPast
}

type SprintPast interface {
	// In order of closing. The caller checks visibility of the issue.
	PastSprints(ctx context.Context, task int64) ([]TaskSprint, error)
}

type SprintTx interface {
	SprintRepo
	InsertSprint(ctx context.Context, name string, sp Sprint) (int64, error)
	// The issues of the draft stay in it.
	FillDraft(ctx context.Context, name string, sp Sprint) (id int64, found bool, err error)
	SaveSprint(ctx context.Context, id int64, sp *Sprint) error
	// Dates, goal, capacity and committed SP come from sp.
	Activate(ctx context.Context, id int64, sp *Sprint) error
	Freeze(ctx context.Context, id int64) error
	Close(ctx context.Context, id int64, scope int) error
	Remove(ctx context.Context, id int64) error
	// While the sprint is still active.
	SnapBurndown(ctx context.Context) error
}

type SprintTaskOps interface {
	ProjectOf(ctx context.Context, task int64) (string, error)
	// nil means the backlog; moves updated_at.
	MoveTask(ctx context.Context, task int64, to *int64) error
	SetStatus(ctx context.Context, task int64, status string) error
	DetachAll(ctx context.Context, sprint int64) error
}

type SprintUnit interface {
	Sink
	SprintTaskOps
	Author(a string) string
	Today() string
	Workflows() WorkflowReader
	ResolveSprint(ctx context.Context, ref string) (*int64, bool, error)
	// The same transaction.
	Tasks() Tx
	// on puts into the draft, off into no sprint; touch moves updated_at.
	SetNextSprint(ctx context.Context, task int64, on, touch bool) error
	SprintTx() SprintTx
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

type SprintUnits interface {
	Write(ctx context.Context, fn func(SprintUnit) error) error
}
