package issue

import "context"

const (
	CountByStatus   = "status"
	CountByStatusID = "status_id" // the number of the status as text
	CountByPriority = "priority"
	CountByType     = "type"
	CountByCategory = "category"
)

// Число задач — по видимым читающему проектам.
type (
	SuggestStatus struct {
		ID                                    int64
		Key, Label, Category, Color, Workflow string
	}
	SuggestProject struct {
		Key, Name, Color string
		Archived         bool
		Tasks            int
	}
	SuggestLabel struct {
		Key, Color string
		Tasks      int
	}
	SuggestAssignee struct {
		Name  string // the signature
		Tasks int
		// empty when it is the signature, the account is disabled or there is none
		Display string
		Human   bool
	}
	SuggestSprint struct {
		Name, State string
		Tasks       int
	}
	SuggestVersion struct {
		Name, Status, Projects string
		Tasks                  int
	}
	SuggestIssue struct{ Key, Title string }
)

// Видимость проектов — предикат из принципала в самих запросах.
type SuggestRepo interface {
	ValidateJQL(ctx context.Context, jql string) error
	// every custom field, archived ones included
	CustomFields(ctx context.Context) ([]FieldDef, error)
	Types(ctx context.Context) (Types, error)
	// by: статус (ключ), приоритет (число строкой), тип, категория.
	TaskCounts(ctx context.Context, by string) (map[string]int, error)
	// projects — ключ, префикс или имя; пусто — все.
	Statuses(ctx context.Context, projects []string) ([]SuggestStatus, error)
	Projects(ctx context.Context) ([]SuggestProject, error)
	// byteOrder — побайтовый порядок равных.
	Labels(ctx context.Context, byteOrder bool) ([]SuggestLabel, error)
	// byteOrder — побайтовый порядок равных.
	Assignees(ctx context.Context, byteOrder bool) ([]SuggestAssignee, error)
	// До 60.
	Sprints(ctx context.Context) ([]SuggestSprint, error)
	SprintNames(ctx context.Context) ([]SuggestSprint, error)
	// До 60.
	Versions(ctx context.Context) ([]SuggestVersion, error)
	VersionNames(ctx context.Context) ([]SuggestVersion, error)
	// До 40 последних тронутых.
	Issues(ctx context.Context, epicsOnly bool) ([]SuggestIssue, error)
}
