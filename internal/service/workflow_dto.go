package service

import (
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// JSON-форма DTO — контракт API, её стерегут эталоны.

// StatusDTO — статус процесса наружу.
type StatusDTO struct {
	ID         int64  `json:"id,omitempty"` // номер статуса: во входе правки процесса признак переименования ключа
	Key        string `json:"key"`
	Label      string `json:"label"`
	Color      string `json:"color"`
	Category   string `json:"category"`
	WIP        *int   `json:"wip,omitempty"`
	WaitsOwner bool   `json:"waits_owner,omitempty"`
	Queue      bool   `json:"queue,omitempty"`
}

// TransitionDTO — разрешённый переход наружу.
type TransitionDTO struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// WorkflowDTO — процесс наружу: статусы в порядке процесса, переходы, проекты.
type WorkflowDTO struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Default     bool            `json:"default"`
	Statuses    []StatusDTO     `json:"statuses"`
	Transitions []TransitionDTO `json:"transitions"`
	Projects    []string        `json:"projects"`
	UpdatedAt   string          `json:"updated_at"`
}

// WorkflowView — процесс со справочниками для редактора и клиентов.
type WorkflowView struct {
	WorkflowDTO
	Allowed    map[string][]string `json:"allowed"`
	Free       bool                `json:"free"`
	Categories []map[string]string `json:"categories"`
	// Counts — карточек в каждом статусе по всем проектам процесса; только администратору.
	Counts map[string]int `json:"counts,omitempty"`
	// ArchivedCounts — то же в архивных проектах: их карточки миграция не трогает.
	ArchivedCounts map[string]int `json:"archived_counts,omitempty"`
}

// StatusInfo — статус глазами всех процессов (список статусов без проекта).
type StatusInfo struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"`
	Category  string   `json:"category"`
	Color     string   `json:"color"`
	Workflows []string `json:"workflows"`
}

func workflowDTO(w *workflow.Workflow) WorkflowDTO {
	d := WorkflowDTO{ID: w.ID, Name: w.Name, Default: w.Default, UpdatedAt: w.UpdatedAt,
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

// WorkflowInputDTO — процесс целиком, как его присылает редактор или агент.
type WorkflowInputDTO struct {
	Name        string            `json:"name"`
	Statuses    []StatusDTO       `json:"statuses"`
	Transitions []TransitionDTO   `json:"transitions"`
	Mapping     map[string]string `json:"mapping"` // удаляемый статус -> куда карточки
	DryRun      bool              `json:"dry_run"`
	Author      string            `json:"author"`
	CopyFrom    int64             `json:"copy_from"` // только при создании
	// NoMoves — применять, только если ни одна карточка не переезжает (ставит MCP, REST — нет).
	NoMoves bool `json:"-"`
	// IfSeen — процесс, каким его видел клиент: изменённый с тех пор — отказ 409 с нынешним; nil — без проверки.
	IfSeen *WorkflowSeenDTO `json:"if_seen,omitempty"`
}

// WorkflowSeenDTO — процесс целиком: без любого из полей — отказ 400.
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

// SeenConflict — подробности отказа по if_seen: что изменили другие и, для процесса, каков он сейчас.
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

// ProjectWorkflowInputDTO — смена процесса проекта.
type ProjectWorkflowInputDTO struct {
	WorkflowID int64             `json:"workflow_id"`
	Mapping    map[string]string `json:"mapping"` // статус старого процесса -> статус нового
	DryRun     bool              `json:"dry_run"`
	Author     string            `json:"author"`
	NoMoves    bool              `json:"-"`
}

// MoveDTO — сколько карточек переедет из статуса в статус.
type MoveDTO struct {
	From         string      `json:"from"`
	FromLabel    string      `json:"from_label"`
	To           string      `json:"to"`
	ToLabel      string      `json:"to_label"`
	Count        int         `json:"count"`
	Archived     int         `json:"archived,omitempty"` // сверх count: карточки архивных проектов
	Required     bool        `json:"required"`           // без явного mapping не применится
	Options      []StatusDTO `json:"options"`
	FromCategory string      `json:"from_category"`
	ToCategory   string      `json:"to_category"`
}

// WorkflowPlanDTO — предпросмотр (и итог) изменения процесса.
type WorkflowPlanDTO struct {
	Changes []string  `json:"changes"`
	Moves   []MoveDTO `json:"moves"`
	Moved   int       `json:"moved"`
	Applied bool      `json:"applied"`
	Backup  string    `json:"backup,omitempty"`
	// Skipped — карточки архивных проектов: изменение их не касается.
	Skipped int `json:"skipped_archived"`
	// NeedBacklog — статуса категории backlog не осталось: назначьте её одному из оставшихся.
	NeedBacklog bool `json:"need_backlog,omitempty"`
	moves       []issue.Move
}

// NoMovesCheck — отказ, если план переносит хоть одну карточку.
func (p *WorkflowPlanDTO) NoMovesCheck() error { return issue.NoMovesCheck(p.moves) }

// Срезы сохраняют nil: JSON различает null и [].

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
	d := &WorkflowPlanDTO{Changes: p.Changes, Moved: p.Moved, Applied: p.Applied, Backup: p.Backup, Skipped: p.Skipped, NeedBacklog: p.NeedBacklog, moves: p.Moves}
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
