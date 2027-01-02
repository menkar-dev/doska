package service

import (
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

type ModeInputDTO struct {
	Mode   string `json:"mode"` // simple or full
	DryRun bool   `json:"dry_run"`
	Author string `json:"author"`
	// set by MCP, not REST
	NoMoves bool `json:"-"`
}

func (in ModeInputDTO) model() issue.ModeInput {
	return issue.ModeInput{Mode: in.Mode, DryRun: in.DryRun, Author: in.Author, NoMoves: in.NoMoves}
}

type ModeMoveDTO struct {
	From      string `json:"from"`
	FromLabel string `json:"from_label"`
	To        string `json:"to"`
	ToLabel   string `json:"to_label"`
	Count     int    `json:"count"`
}

type ModeCountsDTO struct {
	Columns   int `json:"columns"`
	Cards     int `json:"cards"`
	Labels    int `json:"labels"`
	Comments  int `json:"comments"`
	Files     int `json:"files"`
	Sprints   int `json:"sprints"`
	Estimates int `json:"estimates"`
	Epics     int `json:"epics"`
	Links     int `json:"links"`
	Releases  int `json:"releases"`
}

type ModePlanDTO struct {
	Mode    string        `json:"mode"`
	Moves   []ModeMoveDTO `json:"moves"`
	Moved   int           `json:"moved"`
	Applied bool          `json:"applied"`
	Counts  ModeCountsDTO `json:"counts"`
	// only a global administrator may make this switch
	NeedsAdmin bool `json:"needs_admin,omitempty"`
	// the checklist the switch turns on
	Checklist string `json:"checklist,omitempty"`
}

func modePlanDTO(p *issue.ModePlan) *ModePlanDTO {
	if p == nil {
		return nil
	}
	d := &ModePlanDTO{Mode: p.Mode, Moves: []ModeMoveDTO{}, Moved: p.Moved, Applied: p.Applied, Counts: ModeCountsDTO(p.Counts), NeedsAdmin: p.NeedsAdmin, Checklist: p.Checklist}
	for _, m := range p.Moves {
		d.Moves = append(d.Moves, ModeMoveDTO{From: m.From, FromLabel: m.FromLabel, To: m.To, ToLabel: m.ToLabel, Count: m.Count + m.Archived})
	}
	return d
}

type ColumnInputDTO struct {
	Label *string `json:"label"`
	// backlog, active (default), waiting, done, cancelled
	Category string `json:"category"`
	// 0 means first
	Position *int   `json:"position"`
	Author   string `json:"author"`
}

func (in ColumnInputDTO) model() issue.ColumnInput {
	return issue.ColumnInput{Label: in.Label, Category: in.Category, Position: in.Position, Author: in.Author}
}

type ColumnsDTO struct {
	Project string      `json:"project"`
	Columns []StatusDTO `json:"columns"`
}

func columnsDTO(project string, w *workflow.Workflow) *ColumnsDTO {
	if w == nil {
		return nil
	}
	return &ColumnsDTO{Project: project, Columns: workflowDTO(w).Statuses}
}
