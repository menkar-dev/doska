package service

import (
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// JSON-форма задачи — контракт API, её стерегут эталоны; порядок полей — порядок в ответе.

// TaskDTO — задача наружу (REST, MCP, отчёты).
type TaskDTO struct {
	ID          int64    `json:"id"`
	Key         string   `json:"key,omitempty"` // TSK-12; у задачи без проекта ключа нет
	Type        string   `json:"type"`          // task | bug | story | epic | subtask
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    int      `json:"priority"` // 0 = P0 (критично) … 3 = P3 (низкий)
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"` // ветки, коммиты, пути к докам — свободный текст
	Tags        []string `json:"tags"`
	Due         string   `json:"due,omitempty"`            // YYYY-MM-DD
	Start       string   `json:"start_date,omitempty"`     // YYYY-MM-DD, начало (роадмап)
	Points      *int     `json:"estimate,omitempty"`       // story points
	Hours       *float64 `json:"estimate_hours,omitempty"` // необязательная оценка в часах
	Value       *int     `json:"value,omitempty"`          // ценность 1–5
	Rank        string   `json:"rank"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	DoneAt      string   `json:"done_at,omitempty"`

	// Статус глазами процесса проекта.
	StatusLabel string `json:"status_label"`
	Category    string `json:"category"` // backlog | active | waiting | done | cancelled
	// Queue — статус с флагом «очередь»: взята, но не начата.
	Queue           bool   `json:"queue,omitempty"`
	StatusColor     string `json:"status_color,omitempty"`
	WorkflowID      int64  `json:"workflow_id"`
	ProjectName     string `json:"project_name,omitempty"`
	ProjectColor    string `json:"project_color,omitempty"`
	ProjectArchived bool   `json:"project_archived,omitempty"`
	ReadOnly        bool   `json:"read_only,omitempty"` // у читающего нет права писать в проект задачи (viewer)

	FixVersionID *int64 `json:"fix_version_id,omitempty"`
	FixVersion   string `json:"fix_version,omitempty"`
	SprintID     *int64 `json:"sprint_id,omitempty"`
	SprintName   string `json:"sprint,omitempty"`
	SprintState  string `json:"sprint_state,omitempty"`
	NextSprint   bool   `json:"next_sprint,omitempty"`
	// Spent — потрачено по журналу работ; RemainingHours — остаток для показа: явный или вычисленный.
	Spent          float64  `json:"spent_hours"`
	RemainingHours *float64 `json:"remaining_hours,omitempty"`

	PriorityLabel string   `json:"priority_label"`
	Score         *float64 `json:"score,omitempty"` // value / estimate — подсказка, не порядок
	Overdue       bool     `json:"overdue,omitempty"`
	OpenBlockers  []int64  `json:"open_blockers,omitempty"`
	// BlockedByOpen — ключи открытых блокеров (у задачи без проекта — #номер).
	BlockedByOpen []string                      `json:"blocked_by_open"`
	Parent        int64                         `json:"parent,omitempty"`
	Subtasks      *RollupDTO                    `json:"subtasks_summary,omitempty"`
	LeftSprint    bool                          `json:"left_sprint,omitempty"` // в списке закрытого спринта: была в нём при завершении, потом вынута
	Fields        map[string]*ChecklistBlockDTO `json:"fields,omitempty"`      // значения полей-чеклистов, только включённых в проекте
	Warnings      []string                      `json:"warnings,omitempty"`    // принятые этим запросом предупреждения режима warn; только в ответе на правку
}

// RollupDTO — сводка по прямым подзадачам.
type RollupDTO struct {
	Total       int `json:"total"`
	Done        int `json:"done"`
	Points      int `json:"points"`
	DonePoints  int `json:"done_points"`
	Unestimated int `json:"unestimated"`
}

// NewRollupDTO — сводку по подзадачам в JSON-форму.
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

// RelationsDTO — связи задачи с её стороны.
type RelationsDTO struct {
	Blocks       []issue.Ref `json:"blocks"`
	BlockedBy    []issue.Ref `json:"blocked_by"`
	RelatesTo    []issue.Ref `json:"relates_to"`
	Parent       *issue.Ref  `json:"parent,omitempty"`
	Subtasks     []issue.Ref `json:"subtasks"`
	Duplicates   []issue.Ref `json:"duplicates"`
	DuplicatedBy []issue.Ref `json:"duplicated_by"`
}

// TaskDetailDTO — карточка: задача, связи, журнал, переходы, работы, вложения, наблюдатели.
type TaskDetailDTO struct {
	TaskDTO
	Relations   RelationsDTO       `json:"relations"`
	Log         []EntryDTO         `json:"log"`
	Allowed     []workflow.WStatus `json:"allowed_statuses"`
	Worklog     []*WorklogDTO      `json:"worklog"`
	Attachments []*AttachmentDTO   `json:"attachments"`
	Watchers    []*WatcherDTO      `json:"watchers"`
	Sprints     []TaskSprintDTO    `json:"sprints,omitempty"` // все спринты по порядку, нынешний последним
}

// TaskSprintDTO — спринт в истории задачи; outcome и points (SP при завершении) — только у закрытых.
type TaskSprintDTO struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`             // planned | active | closed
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

// SummaryDTO — итоги для шапки бэклога.
type SummaryDTO struct {
	PointsByStatus   map[string]int    `json:"points_by_status"`
	PointsByProject  map[string]int    `json:"open_points_by_project"`
	Remaining        int               `json:"remaining_points"` // всё незакрытое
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

// NewTaskDTO — модель задачи в её JSON-форму.
func NewTaskDTO(t *issue.Task) *TaskDTO {
	if t == nil {
		return nil
	}
	d := &TaskDTO{ID: t.ID, Key: t.Key, Type: t.Type, Title: t.Title, Description: t.Description, Status: t.Status,
		Project: t.Project, Priority: t.Priority, Assignee: t.Assignee, Refs: t.Refs, Tags: t.Tags, Due: t.Due,
		Start: t.Start, Points: t.Points, Hours: t.Hours, Value: t.Value, Rank: t.Rank, CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt, DoneAt: t.DoneAt, StatusLabel: t.StatusLabel, Category: t.Category, Queue: t.Queue,
		StatusColor: t.StatusColor, WorkflowID: t.WorkflowID, ProjectName: t.ProjectName, ProjectColor: t.ProjectColor,
		ProjectArchived: t.ProjectArchived, ReadOnly: t.ReadOnly, FixVersionID: t.FixVersionID, FixVersion: t.FixVersion,
		SprintID: t.SprintID, SprintName: t.SprintName, SprintState: t.SprintState, NextSprint: t.NextSprint, Spent: t.Spent,
		RemainingHours: t.RemainingHours, PriorityLabel: t.PriorityLabel, Score: t.Score, Overdue: t.Overdue,
		OpenBlockers: t.OpenBlockers, BlockedByOpen: t.BlockedByOpen, Parent: t.Parent, LeftSprint: t.LeftSprint,
		Warnings: t.Warnings}
	d.Subtasks = NewRollupDTO(t.Subtasks)
	if t.Fields != nil {
		d.Fields = make(map[string]*ChecklistBlockDTO, len(t.Fields))
		for k, b := range t.Fields {
			d.Fields[k] = &ChecklistBlockDTO{Items: b.Items,
				Progress: ChecklistProgressDTO{Done: b.Progress.Done, Total: b.Progress.Total, RequiredLeft: b.Progress.RequiredLeft}}
		}
	}
	return d
}

// NewTaskDTOs — список задач в JSON-форму; nil остаётся nil.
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

// NewRelationsDTO — связи задачи в JSON-форму.
func NewRelationsDTO(r issue.Relations) RelationsDTO {
	return RelationsDTO{Blocks: r.Blocks, BlockedBy: r.BlockedBy, RelatesTo: r.RelatesTo, Parent: r.Parent,
		Subtasks: r.Subtasks, Duplicates: r.Duplicates, DuplicatedBy: r.DuplicatedBy}
}

// NewTaskDetailDTO — карточка в JSON-форму.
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
		Sprints: taskSprintDTOs(d.Sprints)}
}

// NewSummaryDTO — итоги в JSON-форму.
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

// BulkResultDTO — итог пакетной правки: задачи после правки и спринты, чей состав изменился.
type BulkResultDTO struct {
	Tasks    []*TaskDTO           `json:"tasks"`
	Count    int                  `json:"count"`
	DryRun   bool                 `json:"dry_run,omitempty"`
	Sprints  []store.SprintDelta  `json:"sprints,omitempty"`
	Warnings []store.TaskWarnings `json:"warnings,omitempty"`
}

// NewBulkResultDTO — итог пакета в JSON-форму.
func NewBulkResultDTO(r *store.BulkResult) *BulkResultDTO {
	if r == nil {
		return nil
	}
	return &BulkResultDTO{Tasks: NewTaskDTOs(r.Tasks), Count: r.Count, DryRun: r.DryRun, Sprints: r.Sprints, Warnings: r.Warnings}
}

// Handle — как задачу называть людям: ключ, а без проекта — #номер.
func (t *TaskDTO) Handle() string { return (&issue.Task{ID: t.ID, Key: t.Key}).Handle() }
