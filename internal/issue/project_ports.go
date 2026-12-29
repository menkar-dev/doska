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
	Owner      string // username or agent name; empty — as before, only the owner account
}

type BoardCfg struct {
	ShowBacklog    bool
	CollapseGroups bool
}

// nil — не задано, действует умолчание
type BoardRec struct {
	ShowBacklog    *bool
	CollapseGroups *bool
}

type ChecklistView struct {
	Name string
	ChecklistCfg
}

type ProjectReader interface {
	ProjectState(ctx context.Context, key string) (archived, found bool, err error)
	OpenProjectKeys(ctx context.Context) ([]string, error)
}

type ProjectRepo interface {
	ProjectReader
	// Видимость решает сервис.
	Projects(ctx context.Context, includeArchived bool) ([]*Project, error)
	Project(ctx context.Context, key string) (p *Project, found bool, err error)
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	ProjectExists(ctx context.Context, key string) (bool, error)
	// retired — из истории ключей: их занимать нельзя.
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	// Кроме except.
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	// openOnly — только незакрытые.
	ProjectTasks(ctx context.Context, project string, openOnly bool) ([]Ref, error)
	TaskLabels(ctx context.Context, ids []int64) string
	OtherLinked(ctx context.Context, task int64, project string) ([]int64, error)
	ProjectTaskCount(ctx context.Context, project string) int
	// проекта нет в карте — запись не задана
	BoardRecs(ctx context.Context) (map[string]BoardRec, error)
	ChecklistFieldKeys(ctx context.Context) ([]string, error)
	ChecklistViews(ctx context.Context, project string) (map[string]ChecklistView, error)
}

type ProjectTaskOps interface {
	// Прежние ключи остаются искомыми.
	RetireKeys(ctx context.Context, project, prefix string) error
	RemoveProjectTasks(ctx context.Context, key string) error
}

type ProjectTx interface {
	ProjectRepo
	InsertProject(ctx context.Context, key, name, color string, workflow int64, prefix string) error
	// kind: owner, agent.
	AddKindMembers(ctx context.Context, project, kind, role string) error
	// PutUserMember replaces the roles of an enabled user found by username; id 0 — no such user.
	PutUserMember(ctx context.Context, project, username, role string) (id int64, err error)
	SaveProject(ctx context.Context, key, name, color, prefix string) error
	SetArchived(ctx context.Context, key string) error
	SetProjectWorkflow(ctx context.Context, project string, wid int64) error
	// false — не был в архиве или нет такого.
	Restore(ctx context.Context, key string) (bool, error)
	// Порядок вызовов: задачи, строка проекта, срезы потока, настройки чеклистов и доски.
	RemoveProject(ctx context.Context, key string) error
	RemoveFlowDaily(ctx context.Context, key string) error
	DropChecklistProject(ctx context.Context, key string) error
	DropBoardSettings(ctx context.Context, key string) error
	PutBoardSettings(ctx context.Context, project string, c BoardCfg) error
	// Остальные поля проекта остаются.
	PutChecklist(ctx context.Context, field, project string, c ChecklistCfg) error
}
