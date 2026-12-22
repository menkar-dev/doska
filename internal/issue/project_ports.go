package issue

import "context"

// Project — проект: модель домена. JSON-тегов нет, форма наружу — DTO сервиса.
type Project struct {
	Key        string
	Prefix     string // префикс ключей задач: TSK → TSK-12
	Name       string
	Color      string
	WorkflowID int64
	Workflow   string
	Archived   bool
	ArchivedAt string
	Open       int
	Total      int
}

// ProjectDetail — строка проекта, нужная правке.
type ProjectDetail struct {
	Name, Color, Prefix string
	Archived            bool
}

// ProjectInput — создание и правка проекта; nil-поля не трогаются.
type ProjectInput struct {
	Key        string
	Prefix     *string // пусто при создании — выводится из ключа
	Name       *string
	Color      *string
	WorkflowID int64
	Author     string
}

// BoardCfg — настройка доски одного проекта.
type BoardCfg struct {
	ShowBacklog    bool
	CollapseGroups bool
}

// BoardRec — запись настройки доски как она лежит; nil — не задано, действует умолчание.
type BoardRec struct {
	ShowBacklog    *bool
	CollapseGroups *bool
}

// ChecklistView — настройка вместе с именем поля.
type ChecklistView struct {
	Name string
	ChecklistCfg
}

// ProjectReader — чтения, на которых решается, можно ли писать в проект.
type ProjectReader interface {
	// ProjectState — проект в архиве; found == false, если проекта нет.
	ProjectState(ctx context.Context, key string) (archived, found bool, err error)
	// OpenProjectKeys — ключи проектов не в архиве по возрастанию.
	OpenProjectKeys(ctx context.Context) ([]string, error)
}

// ProjectRepo — порт хранения проектов и их настроек: запросы и сборка модели, без правил и прав.
type ProjectRepo interface {
	ProjectReader
	// Projects — проекты с числом задач: живые по ключу, потом архивные; видимость решает сервис.
	Projects(ctx context.Context, includeArchived bool) ([]*Project, error)
	// Project — проект по ключу; found == false — такого нет.
	Project(ctx context.Context, key string) (p *Project, found bool, err error)
	// ProjectDetail — строка проекта; found == false, если проекта нет.
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	ProjectExists(ctx context.Context, key string) (bool, error)
	// UsedPrefixes — префиксы других проектов и прежние префиксы, которые нельзя занимать (история ключей).
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	// PrefixOwner — проект с таким префиксом, кроме except.
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	// ProjectTasks — задачи проекта по номеру; openOnly — только незакрытые.
	ProjectTasks(ctx context.Context, project string, openOnly bool) ([]Ref, error)
	// TaskLabels — подписи задач для текста журнала настроек.
	TaskLabels(ctx context.Context, ids []int64) string
	// OtherLinked — задачи за пределами проекта, связанные с task.
	OtherLinked(ctx context.Context, task int64, project string) ([]int64, error)
	// ProjectTaskCount — сколько задач в проекте; ошибка чтения — 0.
	ProjectTaskCount(ctx context.Context, project string) int
	// BoardRecs — настройки доски по проектам; проекта нет в карте — запись не задана.
	BoardRecs(ctx context.Context) (map[string]BoardRec, error)
	// ChecklistFieldKeys — ключи полей-чеклистов по возрастанию.
	ChecklistFieldKeys(ctx context.Context) ([]string, error)
	// ChecklistViews — настройка обоих списков проекта.
	ChecklistViews(ctx context.Context, project string) (map[string]ChecklistView, error)
}

// ProjectTaskOps — то, чем сценарии проектов трогают таблицы задач: уйдёт вместе с переводом домена задач.
type ProjectTaskOps interface {
	// RetireKeys кладёт прежние ключи задач проекта в историю ключей: они остаются искомыми.
	RetireKeys(ctx context.Context, project, prefix string) error
	RemoveProjectTasks(ctx context.Context, key string) error
}

// ProjectTx — репозиторий над единицей работы: чтения в ней видят её записи.
type ProjectTx interface {
	ProjectRepo
	InsertProject(ctx context.Context, key, name, color string, workflow int64, prefix string) error
	// AddKindMembers даёт роль в проекте каждому пользователю вида kind (owner, agent).
	AddKindMembers(ctx context.Context, project, kind, role string) error
	SaveProject(ctx context.Context, key, name, color, prefix string) error
	SetArchived(ctx context.Context, key string) error
	SetProjectWorkflow(ctx context.Context, project string, wid int64) error
	// Restore достаёт проект из архива; false — он не был в архиве или его нет.
	Restore(ctx context.Context, key string) (bool, error)
	// Удаление проекта по частям, в порядке вызова: задачи (ProjectTaskOps), строка проекта, срезы потока, настройки чеклистов и доски.
	RemoveProject(ctx context.Context, key string) error
	RemoveFlowDaily(ctx context.Context, key string) error
	DropChecklistProject(ctx context.Context, key string) error
	DropBoardSettings(ctx context.Context, key string) error
	PutBoardSettings(ctx context.Context, project string, c BoardCfg) error
	// PutChecklist пишет настройку списка field в проекте; остальные поля проекта остаются как были.
	PutChecklist(ctx context.Context, field, project string, c ChecklistCfg) error
}
