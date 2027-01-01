package service

import (
	"encoding/json"

	"github.com/menkar-dev/doska/internal/issue"
)

// The JSON shape of issue.NewTask, Patch and BulkInput: the contract of REST and MCP.

// Parent and BlockedBy are written in the same transaction: a wrong number means no issue at all.
type TaskCreateDTO struct {
	Type        string   `json:"type"` // empty: task; with a parent: task in an epic, subtask otherwise
	FixVersion  string   `json:"fix_version"`
	Sprint      string   `json:"sprint"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    string   `json:"priority"`
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"`
	Tags        []string `json:"tags"`
	Due         string   `json:"due"`
	Start       string   `json:"start_date"`
	Points      *int     `json:"estimate"`
	Hours       *float64 `json:"estimate_hours"`
	Value       *int     `json:"value"`
	Author      string   `json:"author"`
	Parent      int64    `json:"parent"`
	BlockedBy   []int64  `json:"blocked_by"`
	// without it an unknown label is refused
	CreateLabels bool `json:"create_labels"`
	AckWarnings  bool `json:"ack_warnings"`
	// custom field values by key
	Values map[string]json.RawMessage `json:"fields"`
}

func (n TaskCreateDTO) model() issue.NewTask {
	return issue.NewTask{Type: n.Type, FixVersion: n.FixVersion, Sprint: n.Sprint, Title: n.Title, Description: n.Description,
		Status: n.Status, Project: n.Project, Priority: n.Priority, Assignee: n.Assignee, Refs: n.Refs, Tags: n.Tags, Due: n.Due,
		Start: n.Start, Points: n.Points, Hours: n.Hours, Value: n.Value, Author: n.Author, Parent: n.Parent, BlockedBy: n.BlockedBy,
		CreateLabels: n.CreateLabels, AckWarnings: n.AckWarnings, Values: n.Values}
}

// nil leaves a field alone; 0 clears estimate, value or hours, an empty string clears the due date
type TaskPatchDTO struct {
	Type        *string                       `json:"type"`
	FixVersion  *string                       `json:"fix_version"`     // "" or "none" removes it
	Sprint      *string                       `json:"sprint"`          // "" or "backlog" takes it out of the sprint
	Remaining   *float64                      `json:"remaining_hours"` // hours; 0 means nothing is left; empty clears it (then counted from the estimate)
	Title       *string                       `json:"title"`
	Description *string                       `json:"description"`
	Status      *string                       `json:"status"`
	Project     *string                       `json:"project"`
	Priority    *string                       `json:"priority"`
	Assignee    *string                       `json:"assignee"`
	Refs        *string                       `json:"refs"`
	Tags        *[]string                     `json:"tags"`
	Due         *string                       `json:"due"`
	Start       *string                       `json:"start_date"` // an empty string clears it
	Points      *int                          `json:"estimate"`
	Hours       *float64                      `json:"estimate_hours"`
	Value       *int                          `json:"value"`
	Fields      map[string]issue.ChecklistOps `json:"fields"`
	Values      map[string]json.RawMessage    `json:"-"`
	// confirms transitions in warn mode
	AckWarnings bool   `json:"ack_warnings"`
	Author      string `json:"author"`
	Comment     string `json:"comment"`
	Reason      string `json:"reason"` // attached to the field change events
	// the edit is refused if the issue has changed since
	IfUpdatedAt  string `json:"if_updated_at"`
	CreateLabels bool   `json:"create_labels"`
	// "" removes it
	Parent *string `json:"-"`
}

// Accepts priority as a number and estimate and value as strings from forms.
func (p *TaskPatchDTO) UnmarshalJSON(b []byte) error {
	var m issue.Patch
	if err := m.UnmarshalJSON(b); err != nil {
		return err
	}
	*p = patchDTO(m)
	return nil
}

func patchDTO(m issue.Patch) TaskPatchDTO {
	return TaskPatchDTO{Type: m.Type, FixVersion: m.FixVersion, Sprint: m.Sprint, Remaining: m.Remaining, Title: m.Title,
		Description: m.Description, Status: m.Status, Project: m.Project, Priority: m.Priority, Assignee: m.Assignee, Refs: m.Refs,
		Tags: m.Tags, Due: m.Due, Start: m.Start, Points: m.Points, Hours: m.Hours, Value: m.Value, Fields: m.Fields, Values: m.Values,
		AckWarnings: m.AckWarnings, Author: m.Author, Comment: m.Comment, Reason: m.Reason, IfUpdatedAt: m.IfUpdatedAt,
		CreateLabels: m.CreateLabels, Parent: m.Parent}
}

func (p TaskPatchDTO) model() issue.Patch {
	return issue.Patch{Type: p.Type, FixVersion: p.FixVersion, Sprint: p.Sprint, Remaining: p.Remaining, Title: p.Title,
		Description: p.Description, Status: p.Status, Project: p.Project, Priority: p.Priority, Assignee: p.Assignee, Refs: p.Refs,
		Tags: p.Tags, Due: p.Due, Start: p.Start, Points: p.Points, Hours: p.Hours, Value: p.Value, Fields: p.Fields, Values: p.Values,
		AckWarnings: p.AckWarnings, Author: p.Author, Comment: p.Comment, Reason: p.Reason, IfUpdatedAt: p.IfUpdatedAt,
		CreateLabels: p.CreateLabels, Parent: p.Parent}
}

// 12, "12", "TSK-12"
type FlexRefDTO string

func (r *FlexRefDTO) UnmarshalJSON(b []byte) error {
	var ref issue.FlexRef
	if err := ref.UnmarshalJSON(b); err != nil {
		return err
	}
	if string(b) != "null" {
		*r = FlexRefDTO(ref)
	}
	return nil
}

// An empty sprint or fix_version means no change; "backlog" and "none" clear.
type TaskBulkDTO struct {
	IDs          []int64    `json:"-"`
	Status       string     `json:"status"`
	Category     string     `json:"category"`
	Assignee     *string    `json:"assignee"`
	Priority     string     `json:"priority"`
	Sprint       string     `json:"sprint"`      // number, name or active; backlog removes
	FixVersion   string     `json:"fix_version"` // number or name; none removes
	AddLabels    []string   `json:"add_labels"`
	RemoveLabels []string   `json:"remove_labels"`
	CreateLabels bool       `json:"create_labels"`
	Type         string     `json:"type"`     // task, bug, story, epic, subtask
	Estimate     *int       `json:"estimate"` // 0 removes the estimate
	Parent       FlexRefDTO `json:"parent"`   // none, 0 or "-" removes it
	Comment      string     `json:"comment"`
	Author       string     `json:"author"`
	// runs in a rolled back transaction, with no writes or notifications
	DryRun      bool              `json:"dry_run"`
	AckWarnings bool              `json:"ack_warnings"`
	IfUpdatedAt map[string]string `json:"if_updated_at"`
	// custom field values set on every issue
	Fields map[string]json.RawMessage `json:"fields"`
}

func (b TaskBulkDTO) model() issue.BulkInput {
	return issue.BulkInput{IDs: b.IDs, Status: b.Status, Category: b.Category, Assignee: b.Assignee, Priority: b.Priority,
		Sprint: b.Sprint, FixVersion: b.FixVersion, AddLabels: b.AddLabels, RemoveLabels: b.RemoveLabels, CreateLabels: b.CreateLabels,
		Type: b.Type, Estimate: b.Estimate, Parent: issue.FlexRef(b.Parent), Comment: b.Comment, Author: b.Author,
		DryRun: b.DryRun, AckWarnings: b.AckWarnings, IfUpdatedAt: b.IfUpdatedAt, Fields: b.Fields}
}

type UndoMoveDTO struct {
	IDs         []int64           `json:"-"`
	IfUpdatedAt map[string]string `json:"if_updated_at"`
	Author      string            `json:"author"`
}
