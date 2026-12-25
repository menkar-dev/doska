package service

import (
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// JSON-форма DTO — контракт API, её стерегут эталоны.

// SprintDTO — спринт наружу (REST, MCP, страницы, отчёты).
type SprintDTO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Goal        string `json:"goal"`
	State       string `json:"state"` // planned | active | closed
	StartDate   string `json:"start_date,omitempty"`
	EndDate     string `json:"end_date,omitempty"`
	Capacity    *int   `json:"capacity,omitempty"` // ёмкость, SP
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
	Committed   *int   `json:"committed,omitempty"` // SP на момент старта
	Tasks       int    `json:"tasks"`
	Done        int    `json:"done"`
	Demo        bool   `json:"demo,omitempty"` // демо рядом с настоящими проектами
	Points      int    `json:"points"`
	DonePoints  int    `json:"done_points"`
	Unestimated int    `json:"unestimated"`
	DaysLeft    *int   `json:"days_left,omitempty"`
	Partial     bool   `json:"partial,omitempty"` // часть задач спринта скрыта: числа — по видимым
	// Только в ответе на создание: отмеченные «следующий спринт», перешедшие в ближайший запланированный
	// (AdoptedInto, не обязательно этот) и не пущенные его правилами.
	AdoptedInto string      `json:"adopted_into,omitempty"`
	Adopted     []issue.Ref `json:"adopted,omitempty"`
	Skipped     []issue.Ref `json:"adopted_skipped,omitempty"`
	// Over и Percent — для шаблонов страниц; в JSON их не было.
	Over    bool `json:"-"`
	Percent int  `json:"-"`
}

// SprintInputDTO — создание и правка спринта, как их присылает клиент; nil — не трогать. Capacity 0 — снять.
type SprintInputDTO struct {
	Name      *string `json:"name"`
	Goal      *string `json:"goal"`
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
	Capacity  *int    `json:"capacity"`
	Author    string  `json:"author"`
	// IfSeen — значения полей, которые видел клиент: изменённое с тех пор — отказ 409. Пусто — без проверки.
	IfSeen map[string]string `json:"if_seen,omitempty"`
}

// CompleteInputDTO — завершение: куда незакрытые ("next", "new", "backlog", номер или имя запланированного).
type CompleteInputDTO struct {
	MoveTo string `json:"move_to"`
	Author string `json:"author"`
	// NewSprint — при move_to=new: имя, цель, даты и ёмкость нового спринта вместо «<имя> (continued)».
	NewSprint *SprintInputDTO `json:"new_sprint,omitempty"`
}

// CompleteResultDTO — итог завершения: спринт после закрытия, перенесённый хвост и куда он ушёл.
type CompleteResultDTO struct {
	Sprint  *SprintDTO  `json:"sprint"`
	Moved   []issue.Ref `json:"moved"`
	MovedTo string      `json:"moved_to,omitempty"` // имя спринта или пусто — бэклог
	// NextSprint — хвост помечен «следующий спринт»; остальное — см. SprintDTO (move_to=new).
	NextSprint  bool        `json:"moved_to_next,omitempty"`
	AdoptedInto string      `json:"adopted_into,omitempty"`
	Adopted     []issue.Ref `json:"adopted,omitempty"`
	Skipped     []issue.Ref `json:"adopted_skipped,omitempty"`
}

// PlanInputDTO — состав спринта одним пакетом; Add и Remove клиент присылает ссылками, адаптер разбирает их в номера.
type PlanInputDTO struct {
	Add         []int64           `json:"-"`
	Remove      []int64           `json:"-"`
	DryRun      bool              `json:"dry_run"`
	Author      string            `json:"author"`
	IfUpdatedAt map[string]string `json:"if_updated_at"` // updated_at, которые видел клиент, по номеру задачи
	// Undo — отмена прошлого действия: начатая задача выходит из спринта без смены статуса; принимается только
	// вместе с if_updated_at на каждую задачу из remove.
	Undo        bool `json:"undo"`
	AckWarnings bool `json:"ack_warnings"`
}

// SprintLoadDTO — объём спринта: SP и число задач.
type SprintLoadDTO struct {
	Points int `json:"points"`
	Tasks  int `json:"tasks"`
}

// PlanResultDTO — итог планирования: спринт до правки, объём после, velocity, затронутые задачи.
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

// BurnDayDTO — день спринта: объём и остаток (nil — день ещё не наступил) и идеальная линия.
type BurnDayDTO struct {
	Day       string  `json:"day"`
	Scope     *int    `json:"scope,omitempty"`
	Remaining *int    `json:"remaining,omitempty"`
	Ideal     float64 `json:"ideal"`
}

// CarriedOverDTO — не законченное к завершению спринта: сколько ушло дальше и ключи задач (удалённые — только в числах).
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
