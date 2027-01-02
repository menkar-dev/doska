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
	// Some issues are hidden, so the numbers cover visible ones only.
	Partial bool
	// The demo sprint on a board with real projects is left out of board-wide selections.
	Demo bool
}

func (sp *Sprint) Over() bool { return sp.Capacity != nil && sp.Points > *sp.Capacity }

func (sp *Sprint) Percent() int {
	if sp.Points == 0 {
		return 0
	}
	return sp.DonePoints * 100 / sp.Points
}

// The repository does not know "today".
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
	IfSeen    map[string]string // see CheckSeen
}

// "next", "new", "backlog", or the number or name of a planned sprint
type CompleteInput struct {
	MoveTo string
	Author string
	// for move_to=new, instead of "<name> (continued)"
	NewSprint *SprintInput
}

// Skipped: held back by rules or the creator's rights, mark intact. Visible to the reader only.
type Adopted struct {
	Into           string
	Tasks, Skipped []Ref
}

// The caller reads Sprint again, as its numbers depend on the principal.
type CompleteResult struct {
	Moved   []Ref
	MovedTo string
	// no planned sprint: the rest is marked
	NextSprint bool
	// Unfinished issues of archived projects are read-only, so they stay in the closed sprint.
	Archived []Ref
	Adopted  Adopted
}

type PlanInput struct {
	Add         []int64
	Remove      []int64
	DryRun      bool
	Author      string
	IfUpdatedAt map[string]string // updated_at values the client saw, by issue number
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
	Reason      string `json:"reason,omitempty"`
	Priority    int    `json:"priority"`
	Points      *int   `json:"estimate,omitempty"`
	// no number and no title
	Hidden bool `json:"hidden,omitempty"`
}

func TaskHref(id int64, key string) string {
	if key != "" {
		return "/browse/" + key
	}
	return "/browse/" + strconv.FormatInt(id, 10)
}

func (r Ref) URL() string { return TaskHref(r.ID, r.Key) }

// without a project it is #number
func (r Ref) Handle() string {
	if r.Key != "" {
		return r.Key
	}
	return "#" + strconv.FormatInt(r.ID, 10)
}

// what will be affected
type ConfirmError struct {
	Msg   string // in English, for logs and tests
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
