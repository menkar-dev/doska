package issue

import "context"

type TaskFilter struct {
	Status          []string
	Category        []string
	Type            []string
	FixVersion      string // number; "none" for no version; a name matches in all projects
	Sprint          string // number, "active" or "none"; a name matches in all projects
	Project         string
	Tag             string
	Q               string // "#12" and "12" also search by number
	Assignee        string // "mine" (owner), "agents" (and unlinked names), "none" or an exact name
	Priority        *int
	Blocked         bool // by blocked_by links (there is no blocked status)
	HasOpenBlockers bool // for older clients
	Parent          int64
	ParentRef       string // resolved in List
	DueBefore       string
	Unestimated     bool
	Backlog         bool // in rank order
	Queued          bool // of the category backlog only what stands in an open sprint
	NextMarked      bool
	IncludeArchived bool
	ArchivedProject bool   // hidden by default, except when filtering by that project
	Sort            string // rank | priority | updated | score | due | created
	Limit           int
	// ORDER BY of the query overrides Sort; a project named in it shows archived ones too.
	JQL string
	// More queries ANDed in (board quick filters); they change neither order nor archived projects.
	Also []string
	// Including archived and long closed ones.
	IDs []int64
	// without Limit
	CountInto *int
	// fills counts by status key instead of the list
	CountByStatus map[string]int
	// the same by status and project
	CountByProject map[string]map[string]int
}

type CardCount struct{ Comments, Files int }

// List visibility is an SQL predicate from the principal; the service checks a single issue and its links.
type TaskRepo interface {
	Task(ctx context.Context, id int64) (t *Task, found bool, err error)
	List(ctx context.Context, f TaskFilter) ([]*Task, error)
	Links(ctx context.Context, id int64) ([]TaskLink, error)
	ProjectOf(ctx context.Context, id int64) (project string, found bool, err error)
	Assignee(ctx context.Context, id int64) (name string, user int64, err error)
	AuthorID(ctx context.Context, id int64) (int64, error)
	ParentOf(ctx context.Context, id int64) (int64, error)
	TaskLabel(ctx context.Context, id int64) string
	ResolveRef(ctx context.Context, ref string) (int64, error)
	Assignees(ctx context.Context) ([]string, error)
	CardCounts(ctx context.Context, project string) (map[int64]CardCount, error)
}
