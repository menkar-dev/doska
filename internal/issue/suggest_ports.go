package issue

import "context"

// Чем считаются задачи в TaskCounts.
const (
	CountByStatus   = "status"
	CountByPriority = "priority"
	CountByType     = "type"
	CountByCategory = "category"
)

// Строки справочников для подсказок JQL и команд. Число задач считается по видимым читающему проектам.
type (
	SuggestStatus  struct{ Key, Label, Category, Color, Workflow string }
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
		Name  string
		Tasks int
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

// SuggestRepo — чтения справочников для подсказок и разбора команд: соединяют несколько доменов, правил нет.
// Видимость проектов — предикат из принципала в самих запросах.
type SuggestRepo interface {
	// ValidateJQL — запрос разбирается и собирается в SQL; иначе отказ с разбором.
	ValidateJQL(ctx context.Context, jql string) error
	// TaskCounts — число видимых задач по значению: статус (ключ), приоритет (число строкой), тип, категория.
	TaskCounts(ctx context.Context, by string) (map[string]int, error)
	// Statuses — статусы процессов по порядку; projects (ключ, префикс или имя) сужает до их процессов, пусто — все.
	Statuses(ctx context.Context, projects []string) ([]SuggestStatus, error)
	// Projects — видимые проекты: живые раньше архивных, по числу задач.
	Projects(ctx context.Context) ([]SuggestProject, error)
	// Labels — метки по числу видимых задач; byteOrder — побайтовый порядок равных.
	Labels(ctx context.Context, byteOrder bool) ([]SuggestLabel, error)
	// Assignees — исполнители видимых задач по числу задач; byteOrder — как у Labels.
	Assignees(ctx context.Context, byteOrder bool) ([]SuggestAssignee, error)
	// Sprints — до 60 спринтов с числом видимых задач: идущий, плановые, закрытые.
	Sprints(ctx context.Context) ([]SuggestSprint, error)
	// SprintNames — все спринты в том же порядке, без счётчиков.
	SprintNames(ctx context.Context) ([]SuggestSprint, error)
	// Versions — до 60 релизов по имени с проектами и числом видимых задач.
	Versions(ctx context.Context) ([]SuggestVersion, error)
	// VersionNames — релизы видимых проектов по имени, без проектов и счётчиков.
	VersionNames(ctx context.Context) ([]SuggestVersion, error)
	// Issues — до 40 последних тронутых видимых задач (epicsOnly — только эпики): ключ и название.
	Issues(ctx context.Context, epicsOnly bool) ([]SuggestIssue, error)
}
