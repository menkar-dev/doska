package issue

import "context"

type CatTotals struct {
	Category      string
	Tasks, Points int
}

// Счётчики без отменённых.
type EpicTotals struct {
	Epic               int64
	MinStart, MaxDue   *string
	Children, Done     int
	Points, DonePoints int
}

// Видимость проектов — предикат из принципала в самих запросах.
type ReportRepo interface {
	OpenCounts(ctx context.Context) (byKind map[string]int, blocked int, err error)
	WaitsOwnerTasks(ctx context.Context) (map[int64]bool, error)
	// Строго до before.
	FlowSeedDay(ctx context.Context, before string) (day string, found bool, err error)
	// Значение — признак «приблизительный».
	FlowDays(ctx context.Context, since string) (map[string]bool, error)
	// project "" — все неархивные.
	FlowSums(ctx context.Context, since, project string, points bool) (map[string]map[string]int, error)
	VersionCategories(ctx context.Context, version int64) ([]CatTotals, error)
	EpicTotals(ctx context.Context, ids []int64) ([]EpicTotals, error)
	StatusChangedAt(ctx context.Context, ids []int64) (map[int64]string, error)
}
