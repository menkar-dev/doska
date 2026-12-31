package issue

import (
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

type Sprint struct {
	ID          int64
	Name        string
	Goal        string
	State       string
	StartDate   string
	EndDate     string
	Capacity    *int
	StartedAt   string
	CompletedAt string
	Committed   *int
	Tasks       int
	Done        int
	Points      int
	DonePoints  int
	Unestimated int
	DaysLeft    *int
	// Часть состава скрыта: числа — только по видимому.
	Partial bool
	// Спринт демо на доске с настоящими проектами: в выборки по всей доске не входит.
	Demo bool
}

func (sp *Sprint) Over() bool { return sp.Capacity != nil && sp.Points > *sp.Capacity }

func (sp *Sprint) Percent() int {
	if sp.Points == 0 {
		return 0
	}
	return sp.DonePoints * 100 / sp.Points
}

// Репозиторий «сегодня» не знает.
func (sp *Sprint) MarkDaysLeft(today string) {
	if sp.State != "active" || sp.EndDate == "" {
		return
	}
	d := daysBetween(today, sp.EndDate)
	sp.DaysLeft = &d
}

func daysBetween(a, b string) int {
	ta, _ := time.Parse(DateLayout, a)
	tb, _ := time.Parse(DateLayout, b)
	return int(tb.Sub(ta).Hours() / 24)
}

type SprintInput struct {
	Name      *string
	Goal      *string
	StartDate *string
	EndDate   *string
	Capacity  *int
	Author    string
	IfSeen    map[string]string // см. CheckSeen
}

// "next" | "new" | "backlog" | номер или имя запланированного
type CompleteInput struct {
	MoveTo string
	Author string
	// при move_to=new, вместо «<имя> (continued)»
	NewSprint *SprintInput
}

// Skipped — кого не пустили правила или права создающего, отметка цела. Только видимые читающему.
type Adopted struct {
	Into           string
	Tasks, Skipped []Ref
}

// Sprint перечитывает вызывающий: числа зависят от принципала.
type CompleteResult struct {
	Moved   []Ref
	MovedTo string
	// запланированного нет: хвост помечен отметкой
	NextSprint bool
	// Unfinished issues of archived projects: read-only, so they stay in the closed sprint.
	Archived []Ref
	Adopted  Adopted
}

type PlanInput struct {
	Add         []int64
	Remove      []int64
	DryRun      bool
	Author      string
	IfUpdatedAt map[string]string // updated_at, которые видел клиент, по номеру задачи
	Undo        bool              // refused: see UndoMove
	AckWarnings bool
}

type Ref struct {
	ID          int64  `json:"id"`
	Key         string `json:"key,omitempty"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Category    string `json:"category"`
	StatusColor string `json:"status_color,omitempty"`
	// why it was not taken into a sprint
	Reason   string `json:"reason,omitempty"`
	Priority int    `json:"priority"`
	Points   *int   `json:"estimate,omitempty"`
	// ни номера, ни заголовка
	Hidden bool `json:"hidden,omitempty"`
}

func TaskHref(id int64, key string) string {
	if key != "" {
		return "/browse/" + key
	}
	return "/browse/" + strconv.FormatInt(id, 10)
}

func (r Ref) URL() string { return TaskHref(r.ID, r.Key) }

// без проекта — #номер
func (r Ref) Handle() string {
	if r.Key != "" {
		return r.Key
	}
	return "#" + strconv.FormatInt(r.ID, 10)
}

// что будет затронуто
type ConfirmError struct {
	Msg   string // по-английски: для логов и тестов
	Key   string
	Args  []any
	Tasks []Ref
	Count int
}

func NewConfirmError(tasks []Ref, count int, key string, a ...any) *ConfirmError {
	e := &ConfirmError{Key: key, Args: a, Tasks: tasks, Count: count}
	e.Msg = e.Text(i18n.LangEN)
	return e
}

func (e *ConfirmError) Error() string { return e.Msg }

func (e *ConfirmError) Text(lang string) string { return i18n.MsgText(lang, e.Key, e.Args) }

func (e *ConfirmError) Code() string { return e.Key }

func (e *ConfirmError) Unwrap() error { return i18n.ErrConflict }
