package service

import (
	"encoding/json"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// DTO экранов и отчётов: JSON — контракт /api/dashboard, /api/reports/*, /api/status и MCP. Задачи держат модель для
// шаблонов страниц, а в JSON уходят через TaskDTO зеркалами MarshalJSON ниже; модель сама не кодируется.

// WaitingTaskDTO — задача, которая ждёт меня, и почему.
type WaitingTaskDTO struct {
	Task   *issue.Task
	Reason string
	// Blocks — ключи моих задач, которых ждёт эта; интерфейс строит подпись сам, по языку.
	Blocks []string
}

// DashCountDTO — счётчик дашборда: сколько открытых задач в работе, в очереди (To Do), ждут, в бэклоге.
// «В работе» — только то, что правда делают: категория active без флага очереди.
type DashCountDTO struct {
	Key   string `json:"key"` // active | queue | waiting | backlog
	Label string `json:"label"`
	N     int    `json:"n"`
}

// BlockerTaskDTO — открытая задача, которая держит другие открытые.
type BlockerTaskDTO struct {
	Task    *issue.Task
	Blocked []int64 // кого держит
}

type DashboardDTO struct {
	Who           string
	Mine          []*issue.Task
	MineTotal     int
	WaitingTotal  int
	BlockersTotal int
	WaitingOnMe   []WaitingTaskDTO
	Blockers      []BlockerTaskDTO
	MineCounts    []DashCountDTO // мои открытые по видам
	BoardCounts   []DashCountDTO // все открытые неархивных проектов
	Sprints       []*SprintDTO
	Releases      []*VersionDTO
	Names         map[string]string // проект → имя, для интерфейса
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
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CompletedAt string `json:"completed_at"`
	Committed   int    `json:"committed"`
	Done        int    `json:"done"`
	Scope       int    `json:"scope"`
	Partial     bool   `json:"partial,omitempty"` // часть задач скрыта: числа — по видимым
	// Перенесённое: не закончено к завершению спринта, SP и задач.
	CarriedOver      int `json:"carried_over"`
	CarriedOverTasks int `json:"carried_over_tasks"`
}

// BurndownReportDTO — отчёт по спринту; CarriedOver — только у закрытого.
type BurndownReportDTO struct {
	Burndown    []BurnDayDTO    `json:"burndown"`
	CarriedOver *CarriedOverDTO `json:"carried_over,omitempty"`
	Sprint      *SprintDTO      `json:"sprint"`
}

type VelocityDTO struct {
	Sprints []VelocitySprintDTO `json:"sprints"` // от старых к новым
	Average float64             `json:"average"` // среднее сделанное за спринт
}

type FlowDayDTO struct {
	Day    string         `json:"day"`
	Values map[string]int `json:"values"` // категория → задач или SP
	Approx bool           `json:"approx,omitempty"`
}

type FlowDTO struct {
	Project string       `json:"project,omitempty"`
	Unit    string       `json:"unit"` // tasks | points
	Days    []FlowDayDTO `json:"days"`
}

type CatCountDTO struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Tasks    int    `json:"tasks"`
	Points   int    `json:"points"`
	Pct      int    `json:"pct"` // доля SP (а без оценок — задач) для полосы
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
	StartFrom  string // start_date | subtasks | created
	EndFrom    string // due | subtasks | version | none
	Children   int    // подзадачи без отменённых
	Done       int
	Points     int
	DonePoints int
	Overdue    bool // срок прошёл, эпик не закрыт
	// Геометрия для страницы, проценты ширины шкалы.
	X     float64
	W     float64
	Pct   float64 // доля готового (по задачам)
	DoneW float64 // ширина готовой части
	Open  bool    // без срока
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
	X     float64
	Label string
	// Для шаблонов: подпись по языку интерфейса (tickLabel). В JSON не попадают.
	Week     bool      `json:"-"` // деление по понедельнику: подпись «дд.мм»
	At       time.Time `json:"-"`
	ShowYear bool      `json:"-"` // у месяца дописать год
}

type RoadmapDTO struct {
	Project string            `json:"project"`
	From    string            `json:"from"`
	To      string            `json:"to"`
	Today   string            `json:"today"`
	Items   []*RoadmapItemDTO `json:"items"`
	// Для страницы.
	Ticks  []RoadmapTickDTO `json:"-"`
	TodayX float64          `json:"-"`
	Height int              `json:"-"`
}

// StatusCounterDTO — крупный счётчик: сколько задач в статусе и сколько в них SP. У статусов категории done есть ещё
// «за последние 7 дней».
type StatusCounterDTO struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Category string `json:"category,omitempty"`
	Color    string `json:"color,omitempty"`
	Marker   bool   `json:"marker,omitempty"` // Blocked: считается по связям, а не по статусу
	N        int    `json:"n"`
	SP       int    `json:"sp"`
	N7       *int   `json:"n_7d,omitempty"`
	SP7      *int   `json:"sp_7d,omitempty"`
	Href     string `json:"href"`
}

// StatusCatDTO — число задач группы в одной категории.
type StatusCatDTO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	N     int    `json:"n"`
}

// StatusGroupDTO — строка «по проектам» или «по эпикам».
type StatusGroupDTO struct {
	Key    string         `json:"key"`
	Name   string         `json:"name"`
	Handle string         `json:"handle,omitempty"` // у эпика — ключ
	Color  string         `json:"color,omitempty"`
	Href   string         `json:"href,omitempty"`
	Total  int            `json:"total"`
	Cats   []StatusCatDTO `json:"by_category"`
	SP     int            `json:"sp"`
	DoneSP int            `json:"sp_done"`
	Pct    int            `json:"pct"`
}

// StatusColDTO — столбец матрицы.
type StatusColDTO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
}

// MatrixCellDTO — ячейка: сколько задач эпика в статусе; Href — поиск по ним.
type MatrixCellDTO struct {
	N    int    `json:"n"`
	Href string `json:"href,omitempty"`
}

// MatrixRowDTO — строка матрицы: эпик (или «без эпика»).
type MatrixRowDTO struct {
	Handle string          `json:"handle,omitempty"`
	Name   string          `json:"name"`
	Total  int             `json:"total"`
	Cells  []MatrixCellDTO `json:"cells"`
}

// StatusRowDTO — строка списка: задача и давность в статусе.
type StatusRowDTO struct {
	ID       int64       `json:"id"`
	Key      string      `json:"key"`
	Title    string      `json:"title"`
	Status   string      `json:"status"`
	Assignee string      `json:"assignee,omitempty"`
	Since    string      `json:"since"` // когда задача стала в этот статус
	Age      string      `json:"age"`   // «3 d»
	AgeHours int         `json:"age_hours"`
	Blockers []string    `json:"blocked_by,omitempty"`
	Task     *issue.Task `json:"-"`
}

// StatusListDTO — список «ждёт меня», «на ревью» и т. п.
type StatusListDTO struct {
	Key   string         `json:"key"`
	Title string         `json:"title"`
	Total int            `json:"total"`
	Href  string         `json:"href,omitempty"`
	Rows  []StatusRowDTO `json:"rows"`
}

// StatusMatrixDTO — эпик × статус.
type StatusMatrixDTO struct {
	Cols []StatusColDTO `json:"columns"`
	Rows []MatrixRowDTO `json:"rows"`
}

// StatusReportDTO — весь экран.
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
