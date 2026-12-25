package issue

import (
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Sprint — спринт доски с числами по составу; Tasks…Unestimated считаются «сейчас»: отменённые не в счёте.
// Модель домена: без JSON-тегов, форма наружу — service.SprintDTO.
type Sprint struct {
	ID          int64
	Name        string
	Goal        string
	State       string // planned | active | closed
	StartDate   string
	EndDate     string
	Capacity    *int // ёмкость, SP
	StartedAt   string
	CompletedAt string
	Committed   *int // SP на момент старта
	Tasks       int
	Done        int
	Points      int
	DonePoints  int
	Unestimated int
	DaysLeft    *int
	// Partial — часть состава от читающего скрыта: числа — только по видимому.
	Partial bool
	// Demo — спринт демо на доске с настоящими проектами: в выборки по всей доске он не входит.
	Demo bool
}

// Over — запланировано больше ёмкости.
func (sp *Sprint) Over() bool { return sp.Capacity != nil && sp.Points > *sp.Capacity }

func (sp *Sprint) Percent() int {
	if sp.Points == 0 {
		return 0
	}
	return sp.DonePoints * 100 / sp.Points
}

// MarkDaysLeft ставит дни до конца идущего спринта на день today: репозиторий «сегодня» не знает.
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

// SprintInput — создание и правка; nil — не трогать. Capacity 0 — снять.
type SprintInput struct {
	Name      *string
	Goal      *string
	StartDate *string
	EndDate   *string
	Capacity  *int
	Author    string
	IfSeen    map[string]string // см. CheckSeen
}

// CompleteInput — куда незакрытые: "next" — ближайший запланированный, "new" —
// новый спринт, "backlog" — вне спринта, или номер/имя запланированного спринта.
type CompleteInput struct {
	MoveTo string
	Author string
	// NewSprint — при move_to=new: имя, цель, даты и ёмкость нового спринта вместо «<имя> (continued)».
	NewSprint *SprintInput
}

// Adopted — что из отмеченных «следующий» ушло в ближайший запланированный (Into) при заведении спринта;
// Skipped — кого правила не пустили, отметка цела. Только видимые читающему задачи.
type Adopted struct {
	Into           string
	Tasks, Skipped []Ref
}

// CompleteResult — итог завершения; Sprint перечитывает вызывающий: числа зависят от принципала.
type CompleteResult struct {
	Moved   []Ref
	MovedTo string // имя спринта или пусто — бэклог
	// NextSprint — хвост помечен «следующий спринт»: запланированного нет.
	NextSprint bool
	Adopted    Adopted
}

// PlanInput — состав спринта одним пакетом.
type PlanInput struct {
	Add         []int64
	Remove      []int64
	DryRun      bool
	Author      string
	IfUpdatedAt map[string]string // updated_at, которые видел клиент, по номеру задачи
	// Undo — это отмена прошлого действия: начатая задача выходит из спринта без
	// смены статуса. Принимается только вместе с if_updated_at на каждую задачу
	// из remove — сервер убеждается, что с момента добавления её не трогали.
	Undo        bool
	AckWarnings bool
}

// Ref — короткая ссылка на задачу: связи, списки подтверждений, перенесённый хвост.
type Ref struct {
	ID          int64  `json:"id"`
	Key         string `json:"key,omitempty"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Category    string `json:"category"`
	StatusColor string `json:"status_color,omitempty"`
	Priority    int    `json:"priority"`
	Points      *int   `json:"estimate,omitempty"`
	// Hidden — задача из проекта, который читающему не виден: ни номера, ни заголовка.
	Hidden bool `json:"hidden,omitempty"`
}

// TaskHref — адрес страницы задачи: единственное место, где он собирается.
func TaskHref(id int64, key string) string {
	if key != "" {
		return "/browse/" + key
	}
	return "/browse/" + strconv.FormatInt(id, 10)
}

// URL — адрес страницы задачи на конце связи.
func (r Ref) URL() string { return TaskHref(r.ID, r.Key) }

// Handle — ключ, а без проекта — #номер.
func (r Ref) Handle() string {
	if r.Key != "" {
		return r.Key
	}
	return "#" + strconv.FormatInt(r.ID, 10)
}

// ConfirmError — действие требует подтверждения: в ответе то, что будет
// затронуто (открытые задачи архивируемого проекта, число карточек).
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

// Text — что будет затронуто и как подтвердить, на языке запроса.
func (e *ConfirmError) Text(lang string) string { return i18n.MsgText(lang, e.Key, e.Args) }

func (e *ConfirmError) Code() string { return e.Key }

func (e *ConfirmError) Unwrap() error { return i18n.ErrConflict }
