package service

import (
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

type SprintDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Goal        string `json:"goal"`
	State       string `json:"state"`
	StartDate   string `json:"start_date,omitempty"`
	EndDate     string `json:"end_date,omitempty"`
	Capacity    *int   `json:"capacity,omitempty"`
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
	Committed   *int   `json:"committed,omitempty"`
	Tasks       int    `json:"tasks"`
	Done        int    `json:"done"`
	Demo        bool   `json:"demo,omitempty"` // demo next to real projects
	Points      int    `json:"points"`
	DonePoints  int    `json:"done_points"`
	Unestimated int    `json:"unestimated"`
	DaysLeft    *int   `json:"days_left,omitempty"`
	Partial     bool   `json:"partial,omitempty"` // some issues are hidden: the numbers cover the visible ones
	// In the answer to a create only; AdoptedInto need not be this sprint.
	AdoptedInto string      `json:"adopted_into,omitempty"`
	Adopted     []issue.Ref `json:"adopted,omitempty"`
	Skipped     []issue.Ref `json:"adopted_skipped,omitempty"`
	// for templates, not in JSON
	Over    bool `json:"-"`
	Percent int  `json:"-"`
}

// nil leaves a field alone; Capacity 0 clears it
type SprintInputDTO struct {
	Name      *string `json:"name"`
	Goal      *string `json:"goal"`
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
	Capacity  *int    `json:"capacity"`
	Author    string  `json:"author"`
	// 409 when it changed since then; empty skips the check
	IfSeen map[string]string `json:"if_seen,omitempty"`
}

// "next", "new", "backlog", or the number or name of a planned one
type CompleteInputDTO struct {
	MoveTo string `json:"move_to"`
	Author string `json:"author"`
	// with move_to=new, instead of "<name> (continued)"
	NewSprint *SprintInputDTO `json:"new_sprint,omitempty"`
}

type CompleteResultDTO struct {
	Sprint  *SprintDTO  `json:"sprint"`
	Moved   []issue.Ref `json:"moved"`
	MovedTo string      `json:"moved_to,omitempty"` // sprint name, empty for the backlog
	// the tail is marked "next sprint"
	NextSprint bool `json:"moved_to_next,omitempty"`
	// unfinished issues of archived projects, left in the closed sprint
	Archived    []issue.Ref `json:"archived_kept,omitempty"`
	AdoptedInto string      `json:"adopted_into,omitempty"`
	Adopted     []issue.Ref `json:"adopted,omitempty"`
	Skipped     []issue.Ref `json:"adopted_skipped,omitempty"`
}

// The client sends Add and Remove as references; the adapter resolves them to numbers.
type PlanInputDTO struct {
	Add         []int64           `json:"-"`
	Remove      []int64           `json:"-"`
	DryRun      bool              `json:"dry_run"`
	Author      string            `json:"author"`
	IfUpdatedAt map[string]string `json:"if_updated_at"`
	// refused: a move is taken back by /issues/undo-move
	Undo        bool `json:"undo"`
	AckWarnings bool `json:"ack_warnings"`
}

type SprintLoadDTO struct {
	Points int `json:"points"`
	Tasks  int `json:"tasks"`
}

type PlanResultDTO struct {
	Sprint   *SprintDTO           `json:"sprint"`
	Velocity float64              `json:"velocity"`
	After    SprintLoadDTO        `json:"after"`
	DryRun   bool                 `json:"dry_run,omitempty"`
	Count    int                  `json:"count"`
	Tasks    []*TaskDTO           `json:"tasks"`
	Failures []store.BulkFailure  `json:"failures"`
	Warnings []store.TaskWarnings `json:"warnings,omitempty"`
}

type BurnDayDTO struct {
	Day       string  `json:"day"`
	Scope     *int    `json:"scope,omitempty"`
	Remaining *int    `json:"remaining,omitempty"`
	Ideal     float64 `json:"ideal"`
}

// deleted ones appear in the numbers only
type CarriedOverDTO struct {
	Tasks  int      `json:"tasks"`
	Points int      `json:"points"`
	Keys   []string `json:"keys"`
}

func sprintDTO(sp *issue.Sprint) *SprintDTO {
	if sp == nil {
		return nil
	}
	return &SprintDTO{ID: sp.ID, Name: sp.Name, Goal: sp.Goal, State: sp.State, StartDate: sp.StartDate, EndDate: sp.EndDate,
		Demo: sp.Demo, Capacity: sp.Capacity, StartedAt: sp.StartedAt, CompletedAt: sp.CompletedAt, Committed: sp.Committed,
		Tasks: sp.Tasks, Done: sp.Done, Points: sp.Points, DonePoints: sp.DonePoints, Unestimated: sp.Unestimated,
		DaysLeft: sp.DaysLeft, Partial: sp.Partial, Over: sp.Over(), Percent: sp.Percent()}
}

func sprintDTOs(ss []*issue.Sprint) []*SprintDTO {
	out := make([]*SprintDTO, len(ss))
	for i, sp := range ss {
		out[i] = sprintDTO(sp)
	}
	return out
}

func burnDayDTOs(days []issue.BurnDay) []BurnDayDTO {
	out := make([]BurnDayDTO, len(days))
	for i, d := range days {
		out[i] = BurnDayDTO{Day: d.Day, Scope: d.Scope, Remaining: d.Remaining, Ideal: d.Ideal}
	}
	return out
}

func (in SprintInputDTO) model() issue.SprintInput {
	return issue.SprintInput{Name: in.Name, Goal: in.Goal, StartDate: in.StartDate, EndDate: in.EndDate, Capacity: in.Capacity, Author: in.Author, IfSeen: in.IfSeen}
}

func (in CompleteInputDTO) model() issue.CompleteInput {
	m := issue.CompleteInput{MoveTo: in.MoveTo, Author: in.Author}
	if in.NewSprint != nil {
		ns := in.NewSprint.model()
		m.NewSprint = &ns
	}
	return m
}

func (in PlanInputDTO) model() issue.PlanInput {
	return issue.PlanInput{Add: in.Add, Remove: in.Remove, DryRun: in.DryRun, Author: in.Author,
		IfUpdatedAt: in.IfUpdatedAt, Undo: in.Undo, AckWarnings: in.AckWarnings}
}
