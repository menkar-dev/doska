package issue

import "context"

// TaskFilter — фильтры списка. Пустые поля не фильтруют.
type TaskFilter struct {
	Status          []string // ключи статусов; несколько через запятую в REST
	Category        []string // backlog, active, waiting, done, cancelled
	Type            []string // task, bug, story, epic, subtask
	FixVersion      string   // номер версии, "none" — без версии; имя — во всех проектах
	Sprint          string   // номер спринта, "active" — идущие, "none" — вне спринта; имя — во всех проектах
	Project         string
	Tag             string
	Q               string // поиск по заголовку, описанию, ссылкам; "#12" или "12" ищет и по номеру
	Assignee        string // "mine" — владелец, "agents" — любой не-владелец, иначе точное имя, "none" — без исполнителя
	Priority        *int
	Blocked         bool   // есть открытые блокеры по связям blocked_by (статуса blocked нет)
	HasOpenBlockers bool   // то же; оставлено для прежних клиентов
	Parent          int64  // прямые подзадачи
	ParentRef       string // то же ключом (TSK-12); разрешается в List
	DueBefore       string
	Unestimated     bool
	Backlog         bool   // категория backlog в порядке ранга
	NextMarked      bool   // только с отметкой «следующий спринт»
	IncludeArchived bool   // закрытые старше archiveAfter
	ArchivedProject bool   // и задачи проектов в архиве (по умолчанию скрыты, кроме фильтра по самому проекту)
	Sort            string // rank | priority | updated | score | due | created
	Limit           int
	// JQL — запрос на языке запросов (jql.go); его ORDER BY важнее Sort, а
	// упомянутый в нём project показывает и проекты в архиве.
	JQL string
	// IDs — только эти задачи (вместе с архивом и давно закрытыми).
	IDs []int64
	// CountInto — не выбирать задачи, а посчитать их сюда (без Limit).
	CountInto *int
}

// TaskRepo — чтения задач: решений нет, видимость списка — предикат SQL из принципала; карточку и связи
// сервис проверяет сам.
type TaskRepo interface {
	Task(ctx context.Context, id int64) (t *Task, found bool, err error)
	List(ctx context.Context, f TaskFilter) ([]*Task, error)
	Links(ctx context.Context, id int64) ([]TaskLink, error)
	ProjectOf(ctx context.Context, id int64) (project string, found bool, err error)
	ResolveRef(ctx context.Context, ref string) (int64, error)
	Assignees(ctx context.Context) ([]string, error)
}
