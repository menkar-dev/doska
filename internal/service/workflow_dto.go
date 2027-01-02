package service

import (
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

type StatusDTO struct {
	ID         int64  `json:"id,omitempty"` // in a save, marks a renamed key
	Key        string `json:"key"`
	Label      string `json:"label"`
	Color      string `json:"color"`
	Category   string `json:"category"`
	WIP        *int   `json:"wip,omitempty"`
	WaitsOwner bool   `json:"waits_owner,omitempty"`
	Queue      bool   `json:"queue,omitempty"`
}

type TransitionDTO struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type WorkflowDTO struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Default     bool            `json:"default"`
	Statuses    []StatusDTO     `json:"statuses"`
	Transitions []TransitionDTO `json:"transitions"`
	Projects    []string        `json:"projects"`
	UpdatedAt   string          `json:"updated_at"`
	// the simple project these columns belong to
	Project string `json:"project,omitempty"`
}

type WorkflowView struct {
	WorkflowDTO
	Allowed    map[string][]string `json:"allowed"`
	Free       bool                `json:"free"`
	Categories []map[string]string `json:"categories"`
	// for an administrator only
	Counts map[string]int `json:"counts,omitempty"`
	// the migration does not touch these cards
	ArchivedCounts map[string]int `json:"archived_counts,omitempty"`
	// simple projects that will return to this workflow: it is in use though they do not work by it now
	KeptFor []string `json:"kept_for,omitempty"`
}

type StatusInfo struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"`
	Category  string   `json:"category"`
	Color     string   `json:"color"`
	Workflows []string `json:"workflows"`
}

func workflowDTO(w *workflow.Workflow) WorkflowDTO {
	d := WorkflowDTO{ID: w.ID, Name: w.Name, Default: w.Default, UpdatedAt: w.UpdatedAt, Project: w.Project,
		Statuses: make([]StatusDTO, len(w.Statuses)), Transitions: make([]TransitionDTO, len(w.Transitions)),
		Projects: append([]string{}, w.Projects...)}
	for i, s := range w.Statuses {
		d.Statuses[i] = StatusDTO{ID: s.ID, Key: s.Key, Label: s.Label, Color: s.Color, Category: s.Category, WIP: s.WIP, WaitsOwner: s.WaitsOwner, Queue: s.Queue}
	}
	for i, t := range w.Transitions {
		d.Transitions[i] = TransitionDTO{From: t.From, To: t.To}
	}
	return d
}

func workflowView(w *workflow.Workflow) WorkflowView {
	return WorkflowView{WorkflowDTO: workflowDTO(w), Allowed: w.AllowedMap(), Free: w.Free(), Categories: workflow.CategoryViews(i18n.DefaultLng)}
}

type WorkflowInputDTO struct {
	Name        string            `json:"name"`
	Statuses    []StatusDTO       `json:"statuses"`
	Transitions []TransitionDTO   `json:"transitions"`
	Mapping     map[string]string `json:"mapping"` // removed status to where its cards go
	DryRun      bool              `json:"dry_run"`
	Author      string            `json:"author"`
	CopyFrom    int64             `json:"copy_from"` // on creation only
	// set by MCP, not REST
	NoMoves bool `json:"-"`
	// 409 with the current one if it changed since; nil skips the check
	IfSeen *WorkflowSeenDTO `json:"if_seen,omitempty"`
}

// 400 without either field
type WorkflowSeenDTO struct {
	Name        *string          `json:"name"`
	Statuses    *[]StatusDTO     `json:"statuses"`
	Transitions *[]TransitionDTO `json:"transitions"`
}

func (in *WorkflowSeenDTO) model() *issue.WorkflowSeen {
	if in == nil {
		return nil
	}
	out := &issue.WorkflowSeen{Name: in.Name}
	if in.Statuses != nil {
		ss := statusModels(*in.Statuses)
		out.Statuses = &ss
	}
	if in.Transitions != nil {
		ts := transitionModels(*in.Transitions)
		out.Transitions = &ts
	}
	return out
}

// What others changed and, for a workflow, how it is now.
func SeenConflict(lang string, err error) (changes []string, now *WorkflowDTO) {
	var se *issue.SeenError
	if !errors.As(err, &se) {
		return nil, nil
	}
	for _, c := range se.Changes {
		changes = append(changes, c.Text(lang))
	}
	if se.Now != nil {
		d := workflowDTO(se.Now)
		now = &d
	}
	return changes, now
}

type ProjectWorkflowInputDTO struct {
	WorkflowID int64             `json:"workflow_id"`
	Mapping    map[string]string `json:"mapping"` // old workflow status to new one
	DryRun     bool              `json:"dry_run"`
	Author     string            `json:"author"`
	NoMoves    bool              `json:"-"`
}

type MoveDTO struct {
	From         string      `json:"from"`
	FromLabel    string      `json:"from_label"`
	To           string      `json:"to"`
	ToLabel      string      `json:"to_label"`
	Count        int         `json:"count"`
	Archived     int         `json:"archived,omitempty"` // on top of count: cards of archived projects
	Required     bool        `json:"required"`           // does not apply without an explicit mapping
	Options      []StatusDTO `json:"options"`
	FromCategory string      `json:"from_category"`
	ToCategory   string      `json:"to_category"`
}

type WorkflowPlanDTO struct {
	Changes []string  `json:"changes"`
	Moves   []MoveDTO `json:"moves"`
	Moved   int       `json:"moved"`
	Applied bool      `json:"applied"`
	// cards of archived projects are left as they are
	Skipped int `json:"skipped_archived"`
	// assign the backlog category to one of the remaining statuses
	NeedBacklog bool `json:"need_backlog,omitempty"`
	moves       []issue.Move
}

func (p *WorkflowPlanDTO) NoMovesCheck() error { return issue.NoMovesCheck(p.moves) }

// Slices keep nil: JSON tells null from [].

func (in WorkflowInputDTO) model() issue.WorkflowInput {
	return issue.WorkflowInput{Name: in.Name, Statuses: statusModels(in.Statuses), Transitions: transitionModels(in.Transitions),
		Mapping: in.Mapping, DryRun: in.DryRun, Author: in.Author, CopyFrom: in.CopyFrom, NoMoves: in.NoMoves, IfSeen: in.IfSeen.model()}
}

func (in ProjectWorkflowInputDTO) model() issue.ProjectWorkflowInput {
	return issue.ProjectWorkflowInput{WorkflowID: in.WorkflowID, Mapping: in.Mapping, DryRun: in.DryRun, Author: in.Author, NoMoves: in.NoMoves}
}

func planDTO(p *issue.WorkflowPlan) *WorkflowPlanDTO {
	if p == nil {
		return nil
	}
	d := &WorkflowPlanDTO{Changes: p.Changes, Moved: p.Moved, Applied: p.Applied, Skipped: p.Skipped, NeedBacklog: p.NeedBacklog, moves: p.Moves}
	if p.Moves != nil {
		d.Moves = make([]MoveDTO, len(p.Moves))
		for i, m := range p.Moves {
			d.Moves[i] = MoveDTO{From: m.From, FromLabel: m.FromLabel, To: m.To, ToLabel: m.ToLabel, Count: m.Count, Archived: m.Archived, Required: m.Required,
				Options: statusDTOs(m.Options), FromCategory: m.FromCategory, ToCategory: m.ToCategory}
		}
	}
	return d
}

func statusDTOs(ss []workflow.WStatus) []StatusDTO {
	if ss == nil {
		return nil
	}
	out := make([]StatusDTO, len(ss))
	for i, s := range ss {
		out[i] = StatusDTO{Key: s.Key, Label: s.Label, Color: s.Color, Category: s.Category, WIP: s.WIP, WaitsOwner: s.WaitsOwner, Queue: s.Queue}
	}
	return out
}

func statusModels(ss []StatusDTO) []workflow.WStatus {
	if ss == nil {
		return nil
	}
	out := make([]workflow.WStatus, len(ss))
	for i, s := range ss {
		out[i] = workflow.WStatus{ID: s.ID, Key: s.Key, Label: s.Label, Color: s.Color, Category: s.Category, WIP: s.WIP, WaitsOwner: s.WaitsOwner, Queue: s.Queue}
	}
	return out
}

func transitionModels(ts []TransitionDTO) []workflow.Transition {
	if ts == nil {
		return nil
	}
	out := make([]workflow.Transition, len(ts))
	for i, t := range ts {
		out[i] = workflow.Transition{From: t.From, To: t.To}
	}
	return out
}
