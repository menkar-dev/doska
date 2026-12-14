package issue

import "context"

// StatusDef — статус процесса проекта для экрана статуса.
type StatusDef struct {
	Key, Label, Color, Category string
	Queue, WaitsOwner           bool
}

// StatusLabel — ключ статуса и его подпись: ссылка экрана ищет по подписи.
type StatusLabel struct{ Key, Label string }

// CatTotals — число задач и очков одной категории потока.
type CatTotals struct {
	Category      string
	Tasks, Points int
}

// EpicTotals — свод подзадач эпика: самые ранние и поздние даты и счётчики без отменённых.
type EpicTotals struct {
	Epic               int64
	MinStart, MaxDue   *string
	Children, Done     int
	Points, DonePoints int
}

// ReportRepo — агрегирующие чтения отчётов и экранов: SQL и сборка строк, правил нет. Видимость проектов — предикат
// из принципала в самих запросах.
type ReportRepo interface {
	// OpenCounts — открытые задачи неархивных проектов по видам потока и число держимых блокером.
	OpenCounts(ctx context.Context) (byKind map[string]int, blocked int, err error)
	// WaitsOwnerTasks — задачи, чей статус помечен «ждёт владельца».
	WaitsOwnerTasks(ctx context.Context) (map[int64]bool, error)
	// FlowSeedDay — последний записанный день срезов строго до before.
	FlowSeedDay(ctx context.Context, before string) (day string, found bool, err error)
	// FlowDays — записанные с since дни и признак «приблизительный» у каждого.
	FlowDays(ctx context.Context, since string) (map[string]bool, error)
	// FlowSums — день → категория → сумма задач (или очков) с since; project "" — все неархивные.
	FlowSums(ctx context.Context, since, project string, points bool) (map[string]map[string]int, error)
	// VersionCategories — задачи версии по категориям потока.
	VersionCategories(ctx context.Context, version int64) ([]CatTotals, error)
	// EpicTotals — своды подзадач эпиков из ids (видимых проектов).
	EpicTotals(ctx context.Context, ids []int64) ([]EpicTotals, error)
	// ProcessStatuses — статусы процессов проекта (project "" — всех неархивных) в порядке процесса.
	ProcessStatuses(ctx context.Context, project string) ([]StatusDef, error)
	// StatusWaitsOwner — флаг «ждёт владельца» у статуса в процессе проекта (без проекта — процесс по умолчанию).
	StatusWaitsOwner(ctx context.Context, status, project string) (bool, error)
	// StatusLabels — все статусы всех процессов.
	StatusLabels(ctx context.Context) ([]StatusLabel, error)
	// StatusChangedAt — когда задачи в последний раз сменили статус, по журналу событий.
	StatusChangedAt(ctx context.Context, ids []int64) (map[int64]string, error)
}
