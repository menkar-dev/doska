package issue

import "context"

const (
	CountByStatus   = "status"
	CountByStatusID = "status_id" // the status number as text
	CountByPriority = "priority"
	CountByType     = "type"
	CountByCategory = "category"
)

// Issue counts cover the projects the reader sees.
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
		// empty if it equals the signature, the account is disabled or there is none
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

// The queries filter projects by a predicate from the principal.
type SuggestRepo interface {
	ValidateJQL(ctx context.Context, jql string) error
	// archived ones included
	CustomFields(ctx context.Context) ([]FieldDef, error)
	Types(ctx context.Context) (Types, error)
	// by: status (key), priority (number as text), type or category.
	TaskCounts(ctx context.Context, by string) (map[string]int, error)
	// projects: key, prefix or name; empty means all.
	Statuses(ctx context.Context, projects []string) ([]SuggestStatus, error)
	Projects(ctx context.Context) ([]SuggestProject, error)
	// byteOrder orders ties bytewise.
	Labels(ctx context.Context, byteOrder bool) ([]SuggestLabel, error)
	// byteOrder orders ties bytewise.
	Assignees(ctx context.Context, byteOrder bool) ([]SuggestAssignee, error)
	// Up to 60.
	Sprints(ctx context.Context) ([]SuggestSprint, error)
	SprintNames(ctx context.Context) ([]SuggestSprint, error)
	// Up to 60.
	Versions(ctx context.Context) ([]SuggestVersion, error)
	VersionNames(ctx context.Context) ([]SuggestVersion, error)
	// Up to 40 last touched.
	Issues(ctx context.Context, epicsOnly bool) ([]SuggestIssue, error)
}
