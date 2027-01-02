package issue

import "context"

type Project struct {
	Key        string
	Prefix     string
	Name       string
	Color      string
	WorkflowID int64
	Workflow   string
	Archived   bool
	ArchivedAt string
	Open       int
	Total      int
	Mode       string
}

type ProjectDetail struct {
	Name, Color, Prefix string
	Archived            bool
}

type ProjectInput struct {
	Key        string
	Prefix     *string
	Name       *string
	Color      *string
	WorkflowID int64
	Author     string
	Owner      string // username or agent name; empty means only the owner account
	Mode       string // on creation only; empty means full
}

type ModeState struct {
	Mode string
	// the private columns of the project, 0 if none yet
	Private int64
	// the workflow to return to from simple mode, 0 for the default
	Full     int64
	Workflow int64
	Archived bool
}

type ModeCounts struct {
	Columns, Cards, Labels, Comments, Files    int
	Sprints, Estimates, Epics, Links, Releases int
}

// a card that left a column of simple mode and still stands where the switch put it
type ParkedCard struct {
	MovableTask
	Column, At string
}

type BoardCfg struct {
	ShowBacklog    bool
	CollapseGroups bool
	Columns        []BoardColumn // empty means the default board
}

// An empty non-nil Columns removes the column setting.
type BoardPatch struct {
	ShowBacklog    *bool
	CollapseGroups *bool
	Columns        *[]BoardColumn
}

// nil means unset, so the default applies
type BoardRec struct {
	ShowBacklog    *bool
	CollapseGroups *bool
}

type ChecklistView struct {
	Name string
	ChecklistCfg
	// the project has its own setting, on or off
	Explicit bool
}

type ProjectReader interface {
	ProjectState(ctx context.Context, key string) (archived, found bool, err error)
	OpenProjectKeys(ctx context.Context) ([]string, error)
}

type ProjectRepo interface {
	ProjectReader
	// The service decides visibility.
	Projects(ctx context.Context, includeArchived bool) ([]*Project, error)
	Project(ctx context.Context, key string) (p *Project, found bool, err error)
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	ProjectExists(ctx context.Context, key string) (bool, error)
	// retired keys come from the key history and cannot be taken.
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	// Other than except.
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	// openOnly: unclosed only.
	ProjectTasks(ctx context.Context, project string, openOnly bool) ([]Ref, error)
	TaskLabels(ctx context.Context, ids []int64) string
	OtherLinked(ctx context.Context, task int64, project string) ([]int64, error)
	ProjectTaskCount(ctx context.Context, project string) int
	ModeState(ctx context.Context, key string) (s ModeState, found bool, err error)
	ModeCounts(ctx context.Context, key string) (ModeCounts, error)
	ParkedCards(ctx context.Context, project string) ([]ParkedCard, error)
	// a project missing from the map has no record
	BoardRecs(ctx context.Context) (map[string]BoardRec, error)
	// saved order, only statuses of the project's workflow
	BoardColumns(ctx context.Context, project string) ([]BoardColumn, error)
	ChecklistFieldKeys(ctx context.Context) ([]string, error)
	ChecklistViews(ctx context.Context, project string) (map[string]ChecklistView, error)
}

type ProjectTaskOps interface {
	// Old keys stay searchable.
	RetireKeys(ctx context.Context, project, prefix string) error
	RemoveProjectTasks(ctx context.Context, key string) error
}

type ProjectTx interface {
	ProjectRepo
	InsertProject(ctx context.Context, key, name, color string, workflow int64, prefix string) error
	// kind is owner or agent.
	AddKindMembers(ctx context.Context, project, kind, role string) error
	// Replaces the roles of an enabled user found by username; id 0 means no such user.
	PutUserMember(ctx context.Context, project, username, role string) (id int64, err error)
	SaveProject(ctx context.Context, key, name, color, prefix string) error
	SetArchived(ctx context.Context, key string) error
	SetProjectWorkflow(ctx context.Context, project string, wid int64) error
	// false: it was not archived or does not exist.
	Restore(ctx context.Context, key string) (bool, error)
	// Removal order: issues, project row, flow snapshots, checklist and board settings.
	RemoveProject(ctx context.Context, key string) error
	SetMode(ctx context.Context, key, mode string, wid, full int64) error
	ParkCard(ctx context.Context, task int64, column, at string) error
	DropParked(ctx context.Context, project string) error
	RemoveFlowDaily(ctx context.Context, key string) error
	DropChecklistProject(ctx context.Context, key string) error
	DropBoardSettings(ctx context.Context, key string) error
	PutBoardSettings(ctx context.Context, project string, c BoardCfg) error
	PutBoardColumns(ctx context.Context, project string, cols []BoardColumn) error
	// carries saved columns along a status key rename in workflow wid
	RenameBoardColumns(ctx context.Context, wid int64, ren []StatusRename) error
	// The other fields of the project stay.
	PutChecklist(ctx context.Context, field, project string, c ChecklistCfg) error
}
