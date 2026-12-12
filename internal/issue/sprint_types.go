package issue

import (
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Sprint — спринт доски с числами по составу; Tasks…Unestimated считаются «сейчас»: отменённые не в счёте.
type Sprint struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Goal        string `json:"goal"`
	State       string `json:"state"` // planned | active | closed
	StartDate   string `json:"start_date,omitempty"`
	EndDate     string `json:"end_date,omitempty"`
	Capacity    *int   `json:"capacity,omitempty"` // ёмкость, SP
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
	Committed   *int   `json:"committed,omitempty"` // SP на момент старта
	Tasks       int    `json:"tasks"`
	Done        int    `json:"done"`
	Points      int    `json:"points"`
	DonePoints  int    `json:"done_points"`
	Unestimated int    `json:"unestimated"`
	DaysLeft    *int   `json:"days_left,omitempty"`
}

// Over — запланировано больше ёмкости.
func (sp *Sprint) Over() bool { return sp.Capacity != nil && sp.Points > *sp.Capacity }

func (sp *Sprint) Percent() int {
	if sp.Points == 0 {
		return 0
	}
	return sp.DonePoints * 100 / sp.Points
}

// SprintInput — создание и правка; nil — не трогать. Capacity 0 — снять.
type SprintInput struct {
	Name      *string `json:"name"`
	Goal      *string `json:"goal"`
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
	Capacity  *int    `json:"capacity"`
	Author    string  `json:"author"`
}

// CompleteInput — куда незакрытые: "next" — ближайший запланированный, "new" —
// новый спринт, "backlog" — вне спринта, или номер/имя запланированного спринта.
type CompleteInput struct {
	MoveTo string `json:"move_to"`
	Author string `json:"author"`
	// NewSprint — при move_to=new: имя, цель, даты и ёмкость нового спринта вместо «<имя> (continued)».
	NewSprint *SprintInput `json:"new_sprint,omitempty"`
}

// CompleteResult — итог завершения; Sprint перечитывает вызывающий: числа зависят от принципала.
type CompleteResult struct {
	Sprint  *Sprint `json:"sprint"`
	Moved   []Ref   `json:"moved"`
	MovedTo string  `json:"moved_to,omitempty"` // имя спринта или пусто — бэклог
}

// PlanInput — состав спринта одним пакетом.
type PlanInput struct {
	Add    []int64 `json:"-"`
	Remove []int64 `json:"-"`
	DryRun bool    `json:"dry_run"`
	Author string  `json:"author"`
	// IfUpdatedAt — updated_at, которые видел клиент, по номеру задачи.
	IfUpdatedAt map[string]string `json:"if_updated_at"`
	// Undo — это отмена прошлого действия: начатая задача выходит из спринта без
	// смены статуса. Принимается только вместе с if_updated_at на каждую задачу
	// из remove — сервер убеждается, что с момента добавления её не трогали.
	Undo        bool `json:"undo"`
	AckWarnings bool `json:"ack_warnings"`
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
