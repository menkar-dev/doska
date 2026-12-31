package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Числа по составу — по задачам, видимым принципалу из ctx; DaysLeft репозиторий не заполняет.
type SprintRepo interface {
	SprintNames
	Sprint(ctx context.Context, id int64) (sp *Sprint, found bool, err error)
	Sprints(ctx context.Context, closed bool) ([]*Sprint, error)
	ClosedSprints(ctx context.Context) ([]*Sprint, error)
	ActiveSprint(ctx context.Context) (sp *Sprint, found bool, err error)
	// found == false — нет.
	NextPlanned(ctx context.Context, except int64) (sp *Sprint, found bool, err error)
	SprintByName(ctx context.Context, name string) (id int64, found bool, err error)
	// openOnly — только незакрытые, без архивных проектов.
	SprintTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)
	// Unfinished issues of archived projects.
	ArchivedSprintTasks(ctx context.Context, id int64) ([]Ref, error)
	// visibleOnly — только видимые читающему.
	NextMarked(ctx context.Context, visibleOnly bool) ([]Ref, error)
	SprintProjects(ctx context.Context, id int64) ([]string, error)
	BurndownPoints(ctx context.Context, id int64) ([]BurnPoint, error)
	// Без отменённых.
	BurndownTasks(ctx context.Context, id int64) ([]BurnTask, error)
	// sprint 0 — всех; только видимые задачи.
	ClosedMembers(ctx context.Context, sprint int64) (map[int64][]HistMember, error)
	SprintPast
}

type SprintPast interface {
	// В порядке закрытия. Видимость задачи проверяет вызывающий.
	PastSprints(ctx context.Context, task int64) ([]TaskSprint, error)
}

type SprintTx interface {
	SprintRepo
	InsertSprint(ctx context.Context, name string, sp Sprint) (int64, error)
	// Makes the draft a planned sprint; its issues stay in it.
	FillDraft(ctx context.Context, name string, sp Sprint) (id int64, found bool, err error)
	SaveSprint(ctx context.Context, id int64, sp *Sprint) error
	// Даты, цель, ёмкость и обещанные SP берутся из sp.
	Activate(ctx context.Context, id int64, sp *Sprint) error
	Freeze(ctx context.Context, id int64) error
	Close(ctx context.Context, id int64, scope int) error
	Remove(ctx context.Context, id int64) error
	// Пока спринт ещё идёт.
	SnapBurndown(ctx context.Context) error
}

type SprintTaskOps interface {
	ProjectOf(ctx context.Context, task int64) (string, error)
	// nil — в бэклог; сдвигает updated_at.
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
	// Та же транзакция.
	Tasks() Tx
	// on — into the draft, off — into no sprint; touch — сдвинуть updated_at.
	SetNextSprint(ctx context.Context, task int64, on, touch bool) error
	SprintTx() SprintTx
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

type SprintUnits interface {
	Write(ctx context.Context, fn func(SprintUnit) error) error
}
