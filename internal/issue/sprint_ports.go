package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// SprintRepo — порт хранения спринтов: запросы и сборка модели, без правил. Числа по составу считаются по задачам,
// видимым принципалу из ctx; «сегодня» (DaysLeft) репозиторий не знает.
type SprintRepo interface {
	SprintNames
	// Sprint — спринт с числами по составу; found == false — такого нет.
	Sprint(ctx context.Context, id int64) (sp *Sprint, found bool, err error)
	// Sprints — открытые спринты в порядке доски; closed — и закрытые.
	Sprints(ctx context.Context, closed bool) ([]*Sprint, error)
	// ClosedSprints — закрытые спринты, свежие сверху.
	ClosedSprints(ctx context.Context) ([]*Sprint, error)
	// ActiveSprint — идущий спринт; found == false, если идущего нет.
	ActiveSprint(ctx context.Context) (sp *Sprint, found bool, err error)
	// NextPlanned — ближайший запланированный спринт, кроме except; found == false — его нет.
	NextPlanned(ctx context.Context, except int64) (sp *Sprint, found bool, err error)
	// SprintByName — номер спринта с таким именем.
	SprintByName(ctx context.Context, name string) (id int64, found bool, err error)
	// SprintTasks — задачи спринта по номеру; openOnly — только незакрытые.
	SprintTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)
	// NextMarked — задачи с отметкой «следующий спринт» по номеру; visibleOnly — только видимые читающему.
	NextMarked(ctx context.Context, visibleOnly bool) ([]Ref, error)
	// SprintProjects — проекты задач спринта, видимость не учитывается.
	SprintProjects(ctx context.Context, id int64) ([]string, error)
	// BurndownPoints — снятые точки burndown по дням.
	BurndownPoints(ctx context.Context, id int64) ([]BurnPoint, error)
	// BurndownTasks — видимые читающему задачи состава без отменённых: из них burndown собирают тому, кто видит не всё.
	BurndownTasks(ctx context.Context, id int64) ([]BurnTask, error)
	// ClosedMembers — состав закрытых спринтов на момент закрытия (sprint 0 — всех), только видимые задачи.
	ClosedMembers(ctx context.Context, sprint int64) (map[int64][]HistMember, error)
	SprintPast
}

// SprintPast — прошлое задачи по спринтам.
type SprintPast interface {
	// PastSprints — закрытые спринты, в составе которых задача была при завершении, в порядке закрытия.
	// Видимость задачи проверяет вызывающий.
	PastSprints(ctx context.Context, task int64) ([]TaskSprint, error)
}

// SprintTx — репозиторий над единицей работы: чтения видят её записи; пишет только таблицы спринтов.
type SprintTx interface {
	SprintRepo
	InsertSprint(ctx context.Context, name string, sp Sprint) (int64, error)
	SaveSprint(ctx context.Context, id int64, sp *Sprint) error
	// Activate запускает спринт: даты, цель, ёмкость и обещанные SP берутся из sp.
	Activate(ctx context.Context, id int64, sp *Sprint) error
	// Freeze замораживает состав спринта (задача, SP и категория на этот момент).
	Freeze(ctx context.Context, id int64) error
	Close(ctx context.Context, id int64, scope int) error
	Remove(ctx context.Context, id int64) error
	// SnapBurndown снимает точку burndown активных спринтов, пока спринт ещё идёт.
	SnapBurndown(ctx context.Context) error
}

// SprintTaskOps — записи домена задач, которые нужны завершению и удалению спринта; уйдут вместе с доменом задач.
type SprintTaskOps interface {
	ProjectOf(ctx context.Context, task int64) (string, error)
	// MoveTask переносит задачу в спринт (nil — в бэклог) и сдвигает updated_at.
	MoveTask(ctx context.Context, task int64, to *int64) error
	SetStatus(ctx context.Context, task int64, status string) error
	// DetachAll выводит все задачи из спринта.
	DetachAll(ctx context.Context, sprint int64) error
}

// SprintUnit — единица работы сценариев спринта: репозиторий спринтов, записи задач, события и журнал настроек.
type SprintUnit interface {
	// Sink — события журнала задач, перенесённых из спринта.
	Sink
	SprintTaskOps
	Author(a string) string
	Today() string
	Workflows() WorkflowReader
	ResolveSprint(ctx context.Context, ref string) (*int64, bool, error)
	// Tasks — задачи той же транзакции: отмеченные входят в новый спринт обычной правкой.
	Tasks() Tx
	// SetNextSprint ставит или снимает отметку «следующий спринт»; touch — сдвинуть updated_at.
	SetNextSprint(ctx context.Context, task int64, on, touch bool) error
	SprintTx() SprintTx
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

// SprintUnits — граница транзакции сценариев спринта.
type SprintUnits interface {
	Write(ctx context.Context, fn func(SprintUnit) error) error
}
