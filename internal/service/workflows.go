package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Процессы. Репозиторий (store) отдаёт модель workflow.Workflow, правила над ней — в issue и здесь,
// адаптерам (REST, MCP, страницы) уходит только DTO.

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

func workflowView(w *workflow.Workflow) WorkflowView {
	return WorkflowView{WorkflowDTO: workflowDTO(w), Allowed: w.AllowedMap(), Free: w.Free(), Categories: workflow.CategoryViews(i18n.DefaultLng)}
}

func (s *Service) visible(ctx context.Context, w *workflow.Workflow) *workflow.Workflow {
	return issue.OnlyVisible(w, store.IsAdmin(ctx), func(k string) bool { return store.CanSee(ctx, k) })
}

// workflows — модели всех процессов с видимыми читающему проектами.
func (s *Service) workflows(ctx context.Context) ([]*workflow.Workflow, error) {
	wfs, err := issue.Workflows(s.st.WorkflowRepo())
	if err != nil {
		return nil, err
	}
	for _, w := range wfs {
		s.visible(ctx, w)
	}
	return wfs, nil
}

// Workflows — все процессы: по умолчанию первым, дальше по имени.
func (s *Service) Workflows(ctx context.Context) ([]WorkflowView, error) {
	wfs, err := s.workflows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WorkflowView, len(wfs))
	for i, w := range wfs {
		out[i] = workflowView(w)
	}
	return out, nil
}

// WorkflowList — процессы без справочников (словари клиентов).
func (s *Service) WorkflowList(ctx context.Context) ([]WorkflowDTO, error) {
	wfs, err := s.workflows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WorkflowDTO, len(wfs))
	for i, w := range wfs {
		out[i] = workflowDTO(w)
	}
	return out, nil
}

// Workflow — один процесс; администратору — с числом карточек в каждом статусе.
func (s *Service) Workflow(ctx context.Context, id int64) (*WorkflowView, error) {
	w, err := issue.LoadWorkflow(s.st.WorkflowRepo(), id)
	if err != nil {
		return nil, err
	}
	v := workflowView(s.visible(ctx, w))
	if !store.IsAdmin(ctx) {
		return &v, nil
	}
	if v.Counts, err = store.StatusCounts(s.st.DB, id, false); err != nil {
		return nil, err
	}
	if v.ArchivedCounts, err = store.StatusCounts(s.st.DB, id, true); err != nil {
		return nil, err
	}
	return &v, nil
}

// ProjectWorkflow — процесс проекта; "" — процесс задач без проекта.
func (s *Service) ProjectWorkflow(ctx context.Context, project string) (*WorkflowView, error) {
	w, err := issue.WorkflowOf(s.st.WorkflowRepo(), project)
	if err != nil {
		return nil, err
	}
	v := workflowView(s.visible(ctx, w))
	return &v, nil
}

// AllStatuses — статусы всех процессов: один ключ с одной категорией — одна запись.
func (s *Service) AllStatuses(ctx context.Context) ([]StatusInfo, error) {
	wfs, err := s.workflows(ctx)
	if err != nil {
		return nil, err
	}
	var out []StatusInfo
	idx := map[string]int{}
	for _, w := range wfs {
		for _, st := range w.Statuses {
			k := st.Key + "\x1f" + st.Category
			if i, ok := idx[k]; ok {
				out[i].Workflows = append(out[i].Workflows, w.Name)
				continue
			}
			idx[k] = len(out)
			out = append(out, StatusInfo{Key: st.Key, Label: st.Label, Category: st.Category, Color: st.Color, Workflows: []string{w.Name}})
		}
	}
	return out, nil
}

// StatusNames — имена процесса проекта; "" или неизвестный проект — процесс по умолчанию.
func (s *Service) StatusNames(project, lang string) i18n.Names {
	r := s.st.WorkflowRepo()
	w, err := issue.WorkflowOf(r, project)
	if err != nil && project != "" {
		w, err = issue.WorkflowOf(r, "")
	}
	if err != nil {
		return i18n.FallbackNames(lang)
	}
	return workflow.NamesOfWorkflow(w, lang)
}

// DefaultRoles — имя процесса по умолчанию и роли его статусов.
func (s *Service) DefaultRoles() (string, workflow.StatusRoles, error) {
	w, err := issue.WorkflowOf(s.st.WorkflowRepo(), "")
	if err != nil {
		return "", workflow.StatusRoles{}, err
	}
	return w.Name, w.Roles(), nil
}

// Модели — только страницам, в которых ещё живут правила процесса (доска, задача, планирование);
// остальным адаптерам — DTO.

func (s *Service) WorkflowModel(ctx context.Context, id int64) (*workflow.Workflow, error) {
	w, err := issue.LoadWorkflow(s.st.WorkflowRepo(), id)
	return s.visible(ctx, w), err
}

func (s *Service) ProjectWorkflowModel(ctx context.Context, project string) (*workflow.Workflow, error) {
	w, err := issue.WorkflowOf(s.st.WorkflowRepo(), project)
	return s.visible(ctx, w), err
}

func (s *Service) WorkflowModels(ctx context.Context) ([]*workflow.Workflow, error) {
	return s.workflows(ctx)
}
