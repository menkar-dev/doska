package service

import (
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Процессы наружу: JSON-форма — контракт API, её стерегут эталоны. Модель — workflow.Workflow.

// StatusDTO — статус процесса наружу.
type StatusDTO struct {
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

// workflowDTO — модель в DTO.
func workflowDTO(w *workflow.Workflow) WorkflowDTO {
	d := WorkflowDTO{ID: w.ID, Name: w.Name, Default: w.Default, UpdatedAt: w.UpdatedAt,
		Statuses: make([]StatusDTO, len(w.Statuses)), Transitions: make([]TransitionDTO, len(w.Transitions)),
		Projects: append([]string{}, w.Projects...)}
	for i, s := range w.Statuses {
		d.Statuses[i] = StatusDTO{Key: s.Key, Label: s.Label, Color: s.Color, Category: s.Category, WIP: s.WIP, WaitsOwner: s.WaitsOwner, Queue: s.Queue}
	}
	for i, t := range w.Transitions {
		d.Transitions[i] = TransitionDTO{From: t.From, To: t.To}
	}
	return d
}

// workflowView — DTO со справочниками редактора.
func workflowView(w *workflow.Workflow) WorkflowView {
	return WorkflowView{WorkflowDTO: workflowDTO(w), Allowed: w.AllowedMap(), Free: w.Free(), Categories: workflow.CategoryViews(i18n.DefaultLng)}
}
