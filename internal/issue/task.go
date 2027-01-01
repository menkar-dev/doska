package issue

import (
	"encoding/json"
	"errors"
	"strconv"
)

// Без JSON-тегов: наружу уходит service.TaskDTO. Поля после Rank вычисляются при чтении и в базе не лежат.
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
	Refs        string
	Tags        []string
	Due         string
	Start       string // YYYY-MM-DD
	Points      *int
	Hours       *float64
	Value       *int
	Rank        string
	CreatedAt   string
	UpdatedAt   string
	DoneAt      string

	// ждёт следующий спринт, пока его не завели; SprintID нет
	NextSprint bool

	StatusLabel string
	Category    string
	// взята, но не начата
	Queue bool
	// из спринта в бэклог процесс не пускает
	NoLeave         bool
	StatusColor     string
	WorkflowID      int64
	ProjectName     string
	ProjectColor    string
	ProjectArchived bool
	ReadOnly        bool // нет права писать в проект (viewer)
	Seq             *int64

	FixVersionID *int64
	FixVersion   string
	ReleaseDate  string `json:"-"` // of the fix version
	SprintID     *int64
	SprintName   string
	SprintState  string
	// Минуты; ExplicitMin nil — оценка минус потрачено.
	ExplicitMin    *int
	RemainingMin   *int
	SpentMin       int
	Spent          float64
	RemainingHours *float64

	PriorityLabel string
	Score         *float64
	Overdue       bool
	OpenBlockers  []int64
	BlockedByOpen []string
	// reported by a repository of the task's project
	HasBranch bool
	PullState string // "", open, passed, failed, running, merged, closed
	// для маркера «Blocked by KEY Title»
	BlockerRefs []BlockerRef
	Parent      int64
	Subtasks    *Rollup
	LabelInfo   []*Label
	// был в закрытом спринте при завершении, потом переоткрыт и вынут
	LeftSprint bool
	// Только списки, включённые в проекте.
	Fields map[string]*ChecklistBlock
	// Set values of the custom fields that are not archived.
	Values map[string]json.RawMessage
	// the keys of Values whose field is a text one
	TextValues []string
	// только в ответе на правку с ack_warnings
	Warnings []string
	// отметки чеклистов, JSON
	Custom string

	// the assignee name is linked to a user
	AssigneeLinked bool
	AssigneeID     int64 // 0 — not linked
	AuthorID       int64 // 0 — no account
}

// Забытое кодирование мимо DTO падает, а не меняет ответ молча.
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

func (t *Task) TimeOver() bool { return t.Hours != nil && t.SpentMin > HoursToMin(*t.Hours) }

func (t *Task) ExplicitRemaining() *float64 {
	if t.ExplicitMin == nil {
		return nil
	}
	h := MinToHours(*t.ExplicitMin)
	return &h
}

// Отменённые не считаются ни в итог, ни в готовое.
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

type TaskLink struct {
	Kind     string
	Outgoing bool
	Ref      Ref
	Project  string
}
