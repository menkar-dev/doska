package issue

import "context"

type CatTotals struct {
	Category      string
	Tasks, Points int
}

// Counts leave out cancelled issues.
type EpicTotals struct {
	Epic               int64
	MinStart, MaxDue   *string
	Children, Done     int
	Points, DonePoints int
}

// The queries filter projects by a predicate from the principal.
type ReportRepo interface {
	OpenCounts(ctx context.Context) (byKind map[string]int, blocked int, err error)
	WaitsOwnerTasks(ctx context.Context) (map[int64]bool, error)
	// Strictly before before.
	FlowSeedDay(ctx context.Context, before string) (day string, found bool, err error)
	// The value marks an approximate day.
	FlowDays(ctx context.Context, since string) (map[string]bool, error)
	// project "" means all that are not archived.
	FlowSums(ctx context.Context, since, project string, points bool) (map[string]map[string]int, error)
	VersionCategories(ctx context.Context, version int64) ([]CatTotals, error)
	EpicTotals(ctx context.Context, ids []int64) ([]EpicTotals, error)
	StatusChangedAt(ctx context.Context, ids []int64) (map[int64]string, error)
}
