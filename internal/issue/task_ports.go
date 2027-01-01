package issue

import "context"

type TaskFilter struct {
	Status          []string
	Category        []string
	Type            []string
	FixVersion      string // номер; "none" — без версии; имя — во всех проектах
	Sprint          string // номер, "active", "none"; имя — во всех проектах
	Project         string
	Tag             string
	Q               string // "#12" или "12" ищет и по номеру
	Assignee        string // "mine" — owner, "agents" — агенты и имена без учётной записи, "none" — без исполнителя, иначе точное имя
	Priority        *int
	Blocked         bool // по связям blocked_by (статуса blocked нет)
	HasOpenBlockers bool // для прежних клиентов
	Parent          int64
	ParentRef       string // разрешается в List
	DueBefore       string
	Unestimated     bool
	Backlog         bool // в порядке ранга
	Queued          bool // of the category backlog only what stands in an open sprint
	NextMarked      bool
	IncludeArchived bool
	ArchivedProject bool   // по умолчанию скрыты, кроме фильтра по самому проекту
	Sort            string // rank | priority | updated | score | due | created
	Limit           int
	// ORDER BY запроса важнее Sort; упомянутый в нём project показывает и проекты в архиве.
	JQL string
	// Ещё запросы через И (быстрые фильтры доски); порядок и архивные проекты они не меняют.
	Also []string
	// Вместе с архивом и давно закрытыми.
	IDs []int64
	// без Limit
	CountInto *int
	// вместо списка — число задач по ключам статусов
	CountByStatus map[string]int
	// the same by status and project
	CountByProject map[string]map[string]int
}

type CardCount struct{ Comments, Files int }

// Видимость списка — предикат SQL из принципала; карточку и связи проверяет сервис.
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
