package service

import (
	"encoding/json"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// Issues hold the model for templates and reach JSON as TaskDTO (MarshalJSON below).

type WaitingTaskDTO struct {
	Task   *issue.Task
	Reason string
	// keys of my issues that wait for this one
	Blocks []string
}

// "In progress" is the active category without the queue flag.
type DashCountDTO struct {
	Key   string `json:"key"` // active, queue, waiting or backlog
	Label string `json:"label"`
	N     int    `json:"n"`
}

type BlockerTaskDTO struct {
	Task    *issue.Task
	Blocked []int64 // issues it holds
}

type DashboardDTO struct {
	Who           string
	Mine          []*issue.Task
	MineTotal     int
	WaitingTotal  int
	BlockersTotal int
	WaitingOnMe   []WaitingTaskDTO
	Blockers      []BlockerTaskDTO
	MineCounts    []DashCountDTO // my open issues by kind
	BoardCounts   []DashCountDTO // all open issues of projects that are not archived
	Sprints       []*SprintDTO
	Releases      []*VersionDTO
	Names         map[string]string // project to name
}

func (t WaitingTaskDTO) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Task   *TaskDTO `json:"task"`
		Reason string   `json:"reason"`
	}{NewTaskDTO(t.Task), t.Reason})
}

func (t BlockerTaskDTO) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Task    *TaskDTO `json:"task"`
		Blocked []int64  `json:"blocked"`
	}{NewTaskDTO(t.Task), t.Blocked})
}

func (d DashboardDTO) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Who           string           `json:"who"`
		Mine          []*TaskDTO       `json:"mine"`
		MineTotal     int              `json:"mine_total"`
		WaitingTotal  int              `json:"waiting_total"`
		BlockersTotal int              `json:"blockers_total"`
		WaitingOnMe   []WaitingTaskDTO `json:"waiting_on_me"`
		Blockers      []BlockerTaskDTO `json:"blockers"`
		MineCounts    []DashCountDTO   `json:"mine_counts"`
		BoardCounts   []DashCountDTO   `json:"board_counts"`
		Sprints       []*SprintDTO     `json:"active_sprints"`
		Releases      []*VersionDTO    `json:"next_releases"`
	}{d.Who, NewTaskDTOs(d.Mine), d.MineTotal, d.WaitingTotal, d.BlockersTotal, d.WaitingOnMe, d.Blockers,
		d.MineCounts, d.BoardCounts, d.Sprints, d.Releases})
}

type VelocitySprintDTO struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	CompletedAt      string `json:"completed_at"`
	Committed        int    `json:"committed"`
	Done             int    `json:"done"`
	Scope            int    `json:"scope"`
	Partial          bool   `json:"partial,omitempty"` // some issues are hidden: the numbers cover the visible ones
	CarriedOver      int    `json:"carried_over"`
	CarriedOverTasks int    `json:"carried_over_tasks"`
}

type BurndownReportDTO struct {
	Burndown    []BurnDayDTO    `json:"burndown"`
	CarriedOver *CarriedOverDTO `json:"carried_over,omitempty"`
	Sprint      *SprintDTO      `json:"sprint"`
}

type VelocityDTO struct {
	Sprints []VelocitySprintDTO `json:"sprints"`
	Average float64             `json:"average"` // per sprint
}

type FlowDayDTO struct {
	Day    string         `json:"day"`
	Values map[string]int `json:"values"`
	Approx bool           `json:"approx,omitempty"`
}

type FlowDTO struct {
	Project string       `json:"project,omitempty"`
	Unit    string       `json:"unit"`
	Days    []FlowDayDTO `json:"days"`
}

type CatCountDTO struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Tasks    int    `json:"tasks"`
	Points   int    `json:"points"`
	Pct      int    `json:"pct"` // share of SP, or of issues without estimates
}

type ReleaseProgressDTO struct {
	Version *VersionDTO   `json:"version"`
	Cats    []CatCountDTO `json:"by_category"`
	Overdue bool          `json:"overdue,omitempty"`
}

type RoadmapItemDTO struct {
	Epic       *issue.Task
	Start      string
	End        string
	StartFrom  string // start_date, subtasks or created
	EndFrom    string // due, subtasks, version or none
	Children   int    // without cancelled ones
	Done       int
	Points     int
	DonePoints int
	Overdue    bool // the due date has passed and the epic is open
	// in percent of the scale width
	X     float64
	W     float64
	Pct   float64 // by issues
	DoneW float64 // width of the done part
	Open  bool    // no due date
	Y     int
	TextY int
}

func (it RoadmapItemDTO) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Epic       *TaskDTO `json:"epic"`
		Start      string   `json:"start"`
		End        string   `json:"end,omitempty"`
		StartFrom  string   `json:"start_from"`
		EndFrom    string   `json:"end_from"`
		Children   int      `json:"children"`
		Done       int      `json:"done"`
		Points     int      `json:"points"`
		DonePoints int      `json:"done_points"`
		Overdue    bool     `json:"overdue"`
	}{NewTaskDTO(it.Epic), it.Start, it.End, it.StartFrom, it.EndFrom, it.Children, it.Done, it.Points, it.DonePoints, it.Overdue})
}

type RoadmapTickDTO struct {
	X        float64
	Label    string
	Week     bool      `json:"-"`
	At       time.Time `json:"-"`
	ShowYear bool      `json:"-"`
}

type RoadmapDTO struct {
	Project string            `json:"project"`
	From    string            `json:"from"`
	To      string            `json:"to"`
	Today   string            `json:"today"`
	Items   []*RoadmapItemDTO `json:"items"`
	Ticks   []RoadmapTickDTO  `json:"-"`
	TodayX  float64           `json:"-"`
	Height  int               `json:"-"`
}

// The done category also has a count for the last 7 days.
type StatusCounterDTO struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Category string `json:"category,omitempty"`
	Color    string `json:"color,omitempty"`
	Marker   bool   `json:"marker,omitempty"` // by links, not by status
	N        int    `json:"n"`
	SP       int    `json:"sp"`
	N7       *int   `json:"n_7d,omitempty"`
	SP7      *int   `json:"sp_7d,omitempty"`
	Href     string `json:"href"`
}

type StatusCatDTO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	N     int    `json:"n"`
}

type StatusGroupDTO struct {
	Key    string         `json:"key"`
	Name   string         `json:"name"`
	Handle string         `json:"handle,omitempty"` // the key, for an epic
	Color  string         `json:"color,omitempty"`
	Href   string         `json:"href,omitempty"`
	Total  int            `json:"total"`
	Cats   []StatusCatDTO `json:"by_category"`
	SP     int            `json:"sp"`
	DoneSP int            `json:"sp_done"`
	Pct    int            `json:"pct"`
}

type StatusColDTO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
}

type MatrixCellDTO struct {
	N    int    `json:"n"`
	Href string `json:"href,omitempty"`
}

type MatrixRowDTO struct {
	Handle string          `json:"handle,omitempty"`
	Name   string          `json:"name"`
	Total  int             `json:"total"`
	Cells  []MatrixCellDTO `json:"cells"`
}

type StatusRowDTO struct {
	ID       int64       `json:"id"`
	Key      string      `json:"key"`
	Title    string      `json:"title"`
	Status   string      `json:"status"`
	Assignee string      `json:"assignee,omitempty"`
	Since    string      `json:"since"` // when the issue entered this status
	Age      string      `json:"age"`   // such as "3 d"
	AgeHours int         `json:"age_hours"`
	Blockers []string    `json:"blocked_by,omitempty"`
	Task     *issue.Task `json:"-"`
}

type StatusListDTO struct {
	Key   string         `json:"key"`
	Title string         `json:"title"`
	Total int            `json:"total"`
	Href  string         `json:"href,omitempty"`
	Rows  []StatusRowDTO `json:"rows"`
}

type StatusMatrixDTO struct {
	Cols []StatusColDTO `json:"columns"`
	Rows []MatrixRowDTO `json:"rows"`
}

type StatusReportDTO struct {
	Project  string             `json:"project,omitempty"`
	Label    string             `json:"label,omitempty"`
	Total    int                `json:"total"`
	Counters []StatusCounterDTO `json:"counters"`
	Projects []StatusGroupDTO   `json:"projects"`
	Epics    []StatusGroupDTO   `json:"epics"`
	Matrix   StatusMatrixDTO    `json:"matrix"`
	Lists    []StatusListDTO    `json:"lists"`
	At       string             `json:"at"`
}
