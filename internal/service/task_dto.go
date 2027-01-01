package service

import (
	"encoding/json"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// API contract: golden files guard the shape, and the field order is the order in the answer.

type TaskDTO struct {
	ID          int64    `json:"id"`
	Key         string   `json:"key,omitempty"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    int      `json:"priority"` // 0 = P0 (critical) ... 3 = P3 (low)
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"`
	Tags        []string `json:"tags"`
	Due         string   `json:"due,omitempty"`        // YYYY-MM-DD
	Start       string   `json:"start_date,omitempty"` // YYYY-MM-DD
	Points      *int     `json:"estimate,omitempty"`   // story points
	Hours       *float64 `json:"estimate_hours,omitempty"`
	Value       *int     `json:"value,omitempty"` // 1 to 5
	Rank        string   `json:"rank"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	DoneAt      string   `json:"done_at,omitempty"`

	StatusLabel string `json:"status_label"`
	Category    string `json:"category"`
	// taken but not started
	Queue           bool   `json:"queue,omitempty"`
	StatusColor     string `json:"status_color,omitempty"`
	WorkflowID      int64  `json:"workflow_id"`
	ProjectName     string `json:"project_name,omitempty"`
	ProjectColor    string `json:"project_color,omitempty"`
	ProjectArchived bool   `json:"project_archived,omitempty"`
	ReadOnly        bool   `json:"read_only,omitempty"` // no right to write in the project (viewer)
	AssigneeID      int64  `json:"-"`
	AuthorID        int64  `json:"-"`

	FixVersionID *int64 `json:"fix_version_id,omitempty"`
	FixVersion   string `json:"fix_version,omitempty"`
	SprintID     *int64 `json:"sprint_id,omitempty"`
	SprintName   string `json:"sprint,omitempty"`
	SprintState  string `json:"sprint_state,omitempty"`
	NextSprint   bool   `json:"next_sprint,omitempty"`
	// hours
	Spent          float64  `json:"spent_hours"`
	RemainingHours *float64 `json:"remaining_hours,omitempty"`

	PriorityLabel string   `json:"priority_label"`
	Score         *float64 `json:"score,omitempty"` // a hint, not the order
	Overdue       bool     `json:"overdue,omitempty"`
	OpenBlockers  []int64  `json:"open_blockers,omitempty"`
	// #number for an issue without a project
	BlockedByOpen []string                 `json:"blocked_by_open"`
	HasBranch     bool                     `json:"has_branch,omitempty"`
	PullState     string                   `json:"pull_state,omitempty"`
	Parent        int64                    `json:"parent,omitempty"`
	Subtasks      *RollupDTO               `json:"subtasks_summary,omitempty"`
	LeftSprint    bool                     `json:"left_sprint,omitempty"` // was in a closed sprint at completion and removed later
	Fields        map[string]*TaskFieldDTO `json:"fields"`                // checklists on in the project and set custom values; {} when none
	Warnings      []string                 `json:"warnings,omitempty"`    // only in the answer to an edit with ack_warnings
	// the keys of Fields that hold the value of a text field
	TextValues []string `json:"-"`
}

type RollupDTO struct {
	Total       int `json:"total"`
	Done        int `json:"done"`
	Points      int `json:"points"`
	DonePoints  int `json:"done_points"`
	Unestimated int `json:"unestimated"`
}

func NewRollupDTO(r *issue.Rollup) *RollupDTO {
	if r == nil {
		return nil
	}
	return &RollupDTO{Total: r.Total, Done: r.Done, Points: r.Points, DonePoints: r.DonePoints, Unestimated: r.Unestimated}
}

type ChecklistBlockDTO struct {
	Items    []issue.ChecklistItemState `json:"items"`
	Progress ChecklistProgressDTO       `json:"progress"`
}

type ChecklistProgressDTO struct {
	Done         int `json:"done"`
	Total        int `json:"total"`
	RequiredLeft int `json:"required_left"`
}

type RelationsDTO struct {
	Blocks       []issue.Ref `json:"blocks"`
	BlockedBy    []issue.Ref `json:"blocked_by"`
	RelatesTo    []issue.Ref `json:"relates_to"`
	Parent       *issue.Ref  `json:"parent,omitempty"`
	Subtasks     []issue.Ref `json:"subtasks"`
	Duplicates   []issue.Ref `json:"duplicates"`
	DuplicatedBy []issue.Ref `json:"duplicated_by"`
}

type TaskDetailDTO struct {
	TaskDTO
	Relations   RelationsDTO       `json:"relations"`
	Log         []EntryDTO         `json:"log"`
	Allowed     []workflow.WStatus `json:"allowed_statuses"`
	Worklog     []*WorklogDTO      `json:"worklog"`
	Attachments []*AttachmentDTO   `json:"attachments"`
	Watchers    []*WatcherDTO      `json:"watchers"`
	Sprints     []TaskSprintDTO    `json:"sprints,omitempty"` // the current one comes last
	Git         []TaskGitDTO       `json:"git,omitempty"`
	Screen      []string           `json:"screen,omitempty"` // keys of the fields shown, in order; absent while nothing is configured
}

// outcome and points (SP at completion) are set for closed ones only
type TaskSprintDTO struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Outcome string `json:"outcome,omitempty"` // done | carried_over | cancelled
	Points  *int   `json:"points,omitempty"`
}

func taskSprintDTOs(ps []issue.TaskSprint) []TaskSprintDTO {
	out := make([]TaskSprintDTO, len(ps))
	for i, p := range ps {
		out[i] = TaskSprintDTO{ID: p.ID, Name: p.Name, State: p.State, Outcome: p.Outcome, Points: p.Points}
	}
	return out
}

type SummaryDTO struct {
	PointsByStatus   map[string]int    `json:"points_by_status"`
	PointsByProject  map[string]int    `json:"open_points_by_project"`
	Remaining        int               `json:"remaining_points"` // everything unfinished
	Unestimated      int               `json:"unestimated_open"`
	Open             int               `json:"open_tasks"`
	ByStatus         []StatusPointsDTO `json:"by_status"`
	ArchivedProjects bool              `json:"archived_projects"`
}

type StatusPointsDTO struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Color    string `json:"color,omitempty"`
	Category string `json:"category"`
	Points   int    `json:"points"`
}

func NewTaskDTO(t *issue.Task) *TaskDTO {
	if t == nil {
		return nil
	}
	d := &TaskDTO{ID: t.ID, Key: t.Key, Type: t.Type, Title: t.Title, Description: t.Description, Status: t.Status,
		Project: t.Project, Priority: t.Priority, Assignee: t.Assignee, Refs: t.Refs, Tags: t.Tags, Due: t.Due,
		Start: t.Start, Points: t.Points, Hours: t.Hours, Value: t.Value, Rank: t.Rank, CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt, DoneAt: t.DoneAt, StatusLabel: t.StatusLabel, Category: t.Category, Queue: t.Queue,
		StatusColor: t.StatusColor, WorkflowID: t.WorkflowID, ProjectName: t.ProjectName, ProjectColor: t.ProjectColor,
		ProjectArchived: t.ProjectArchived, ReadOnly: t.ReadOnly, AssigneeID: t.AssigneeID, AuthorID: t.AuthorID, FixVersionID: t.FixVersionID, FixVersion: t.FixVersion,
		SprintID: t.SprintID, SprintName: t.SprintName, SprintState: t.SprintState, NextSprint: t.NextSprint, Spent: t.Spent,
		RemainingHours: t.RemainingHours, PriorityLabel: t.PriorityLabel, Score: t.Score, Overdue: t.Overdue,
		OpenBlockers: t.OpenBlockers, BlockedByOpen: t.BlockedByOpen, HasBranch: t.HasBranch, PullState: t.PullState, Parent: t.Parent, LeftSprint: t.LeftSprint,
		Warnings: t.Warnings}
	d.Subtasks = NewRollupDTO(t.Subtasks)
	d.Fields = make(map[string]*TaskFieldDTO, len(t.Fields)+len(t.Values))
	for k, b := range t.Fields {
		d.Fields[k] = &TaskFieldDTO{ChecklistBlockDTO: &ChecklistBlockDTO{Items: b.Items,
			Progress: ChecklistProgressDTO{Done: b.Progress.Done, Total: b.Progress.Total, RequiredLeft: b.Progress.RequiredLeft}}}
	}
	d.TextValues = t.TextValues
	for k, v := range t.Values {
		d.Fields[k] = &TaskFieldDTO{Custom: v}
	}
	return d
}

func NewTaskDTOs(ts []*issue.Task) []*TaskDTO {
	if ts == nil {
		return nil
	}
	out := make([]*TaskDTO, len(ts))
	for i, t := range ts {
		out[i] = NewTaskDTO(t)
	}
	return out
}

func NewRelationsDTO(r issue.Relations) RelationsDTO {
	return RelationsDTO{Blocks: r.Blocks, BlockedBy: r.BlockedBy, RelatesTo: r.RelatesTo, Parent: r.Parent,
		Subtasks: r.Subtasks, Duplicates: r.Duplicates, DuplicatedBy: r.DuplicatedBy}
}

func NewTaskDetailDTO(d *store.TaskDetail) *TaskDetailDTO {
	if d == nil {
		return nil
	}
	var ws []*WatcherDTO
	if d.Watchers != nil {
		ws = watcherDTOs(d.Watchers)
	}
	return &TaskDetailDTO{TaskDTO: *NewTaskDTO(&d.Task), Relations: NewRelationsDTO(d.Relations), Log: EntryDTOs(d.Log),
		Allowed: d.Allowed, Worklog: worklogDTOs(d.Worklog), Attachments: attachmentDTOs(d.Attachments), Watchers: ws,
		Sprints: taskSprintDTOs(d.Sprints), Git: TaskGitDTOs(d.Git), Screen: d.Screen}
}

func NewSummaryDTO(s *issue.Summary) *SummaryDTO {
	if s == nil {
		return nil
	}
	by := make([]StatusPointsDTO, len(s.ByStatus))
	for i, p := range s.ByStatus {
		by[i] = StatusPointsDTO{Key: p.Key, Label: p.Label, Color: p.Color, Category: p.Category, Points: p.Points}
	}
	return &SummaryDTO{PointsByStatus: s.PointsByStatus, PointsByProject: s.PointsByProject, Remaining: s.Remaining,
		Unestimated: s.Unestimated, Open: s.Open, ByStatus: by, ArchivedProjects: s.ArchivedProjects}
}

type BulkResultDTO struct {
	Tasks    []*TaskDTO           `json:"tasks"`
	Count    int                  `json:"count"`
	DryRun   bool                 `json:"dry_run,omitempty"`
	Sprints  []store.SprintDelta  `json:"sprints,omitempty"`
	Warnings []store.TaskWarnings `json:"warnings,omitempty"`
}

func NewBulkResultDTO(r *store.BulkResult) *BulkResultDTO {
	if r == nil {
		return nil
	}
	return &BulkResultDTO{Tasks: NewTaskDTOs(r.Tasks), Count: r.Count, DryRun: r.DryRun, Sprints: r.Sprints, Warnings: r.Warnings}
}

func (t TaskDTO) TextFields() []string { return t.TextValues }

func (t *TaskDTO) Handle() string { return (&issue.Task{ID: t.ID, Key: t.Key}).Handle() }

// An entry of "fields" is a checklist block (an object) or the value of a custom field.
type TaskFieldDTO struct {
	*ChecklistBlockDTO
	Custom json.RawMessage
}

func (f TaskFieldDTO) MarshalJSON() ([]byte, error) {
	if f.Custom != nil {
		return f.Custom, nil
	}
	return json.Marshal(f.ChecklistBlockDTO)
}

func (f *TaskFieldDTO) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '{' {
		return json.Unmarshal(b, &f.ChecklistBlockDTO)
	}
	f.Custom = append(json.RawMessage(nil), b...)
	return nil
}
