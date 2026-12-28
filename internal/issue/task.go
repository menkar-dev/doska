package issue

import (
	"errors"
	"strconv"
)

// Task — модель задачи: без JSON-тегов, наружу уходит service.TaskDTO. Поля после Rank вычисляются при чтении и в базе не лежат.
type Task struct {
	ID          int64
	Key         string
	Type        string
	Title       string
	Description string
	Status      string
	Project     string
	Priority    int // 0 = P0 (критично) … 3 = P3 (низкий)
	Assignee    string
	Refs        string // ветки, коммиты, пути к докам — свободный текст
	Tags        []string
	Due         string
	Start       string // YYYY-MM-DD, начало (роадмап)
	Points      *int
	Hours       *float64
	Value       *int
	Rank        string
	CreatedAt   string
	UpdatedAt   string
	DoneAt      string

	// NextSprint — ждёт следующий спринт, пока его не завели; тогда SprintID нет.
	NextSprint bool

	StatusLabel string
	Category    string
	// Queue — статус с флагом «очередь»: взята, но не начата.
	Queue bool
	// NoLeave — страница задачи: из спринта в бэклог процесс не пускает.
	NoLeave         bool
	StatusColor     string
	WorkflowID      int64
	ProjectName     string
	ProjectColor    string
	ProjectArchived bool
	ReadOnly        bool // у читающего нет права писать в проект задачи (viewer)
	Seq             *int64

	FixVersionID *int64
	FixVersion   string
	SprintID     *int64
	SprintName   string
	SprintState  string
	// Учёт времени в минутах: явный остаток (nil — оценка минус потрачено),
	// действующий остаток и потрачено по журналу работ.
	ExplicitMin  *int
	RemainingMin *int
	SpentMin     int
	Spent        float64
	// RemainingHours — остаток для показа: явный или вычисленный.
	RemainingHours *float64

	PriorityLabel string
	Score         *float64
	Overdue       bool
	OpenBlockers  []int64
	// BlockedByOpen — ключи открытых блокеров (у задачи без проекта — #номер).
	BlockedByOpen []string
	// BlockerRefs — те же блокеры с названиями, для маркера «Blocked by KEY Title».
	BlockerRefs []BlockerRef
	Parent      int64
	Subtasks    *Rollup
	LabelInfo   []*Label
	// LeftSprint — в списке закрытого спринта: задача была в нём при
	// завершении, потом переоткрыта и вынута (его состав заморожен).
	LeftSprint bool
	// Fields — значения полей-чеклистов; только для списков, включённых в проекте задачи.
	Fields map[string]*ChecklistBlock
	// Warnings — предупреждения режима warn, принятые этим запросом (ack_warnings); только в ответе на правку.
	Warnings []string
	// Custom — tasks.custom как есть (JSON); отметки чеклистов.
	Custom string
}

// MarshalJSON не даёт закодировать модель мимо DTO: забытое место падает, а не меняет ответ молча.
func (Task) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Task:not-encodable:use-service.TaskDTO")
}

func (t *Task) Handle() string {
	if t.Key != "" {
		return t.Key
	}
	return "#" + strconv.FormatInt(t.ID, 10)
}

func (t *Task) URL() string { return TaskHref(t.ID, t.Key) }

func (t *Task) State() *State {
	return &State{
		ID: t.ID, Key: t.Key, Type: t.Type, Title: t.Title, Description: t.Description,
		Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category, Project: t.Project,
		Priority: t.Priority, Assignee: t.Assignee, Refs: t.Refs, Due: t.Due, Start: t.Start,
		Points: t.Points, Hours: t.Hours, Value: t.Value, Seq: t.Seq,
		FixVersionID: t.FixVersionID, FixVersion: t.FixVersion,
		SprintID: t.SprintID, SprintName: t.SprintName, SprintState: t.SprintState, NextSprint: t.NextSprint,
		ExplicitMin: t.ExplicitMin, WorkflowID: t.WorkflowID, ProjectArchived: t.ProjectArchived,
		Custom: t.Custom, DoneAt: t.DoneAt, UpdatedAt: t.UpdatedAt, Rank: t.Rank,
	}
}

func (t *Task) Placed() Placed {
	return Placed{Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category, SprintState: t.SprintState, Handle: t.Handle()}
}

// TimePct — доля потраченного: от потрачено+осталось, а без остатка — от оценки.
func (t *Task) TimePct() int {
	total := 0
	switch {
	case t.RemainingMin != nil:
		total = t.SpentMin + *t.RemainingMin
	case t.Hours != nil:
		total = HoursToMin(*t.Hours)
	}
	if total <= 0 {
		return 0
	}
	return min(100, t.SpentMin*100/total)
}

// TimeOver — потрачено больше оценки.
func (t *Task) TimeOver() bool { return t.Hours != nil && t.SpentMin > HoursToMin(*t.Hours) }

func (t *Task) ExplicitRemaining() *float64 {
	if t.ExplicitMin == nil {
		return nil
	}
	h := MinToHours(*t.ExplicitMin)
	return &h
}

// Rollup — сводка по прямым подзадачам. Отменённые не считаются ни в итог, ни в готовое.
type Rollup struct {
	Total, Done, Points, DonePoints, Unestimated int
}

type BlockerRef struct {
	ID    int64
	Key   string
	Title string
}

func (b BlockerRef) Handle() string {
	if b.Key != "" {
		return b.Key
	}
	return "#" + strconv.FormatInt(b.ID, 10)
}

func (b BlockerRef) URL() string { return TaskHref(b.ID, b.Key) }

type Relations struct {
	Blocks, BlockedBy, RelatesTo []Ref
	Parent                       *Ref
	Subtasks, Duplicates         []Ref
	DuplicatedBy                 []Ref
}

type ChecklistBlock struct {
	Items    []ChecklistItemState
	Progress ChecklistProgress
}

type ChecklistProgress struct {
	Done, Total, RequiredLeft int
}

// TaskLink — связь задачи в строке чтения: вид, направление и ссылка; Project нужен, чтобы сервис скрыл невидимое.
type TaskLink struct {
	Kind     string
	Outgoing bool
	Ref      Ref
	Project  string
}
