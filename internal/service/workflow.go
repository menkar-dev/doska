package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Процессы. Репозиторий (store) отдаёт модель workflow.Workflow, правила над ней — в issue и здесь,
// адаптерам (REST, MCP, страницы) уходит только DTO (workflow_dto.go).

// WorkflowService — сценарии процессов. Без состояния сверх хранилища: Service.Workflows() отдаёт его по вызову.
type WorkflowService struct{ st *store.Store }

// Workflows — сервис процессов.
func (s *Service) Workflows() *WorkflowService { return &WorkflowService{st: s.st} }

func (s *WorkflowService) visible(ctx context.Context, w *workflow.Workflow) *workflow.Workflow {
	return issue.OnlyVisible(w, store.IsAdmin(ctx), func(k string) bool { return store.CanSee(ctx, k) })
}

// workflows — модели всех процессов с видимыми читающему проектами.
func (s *WorkflowService) workflows(ctx context.Context) ([]*workflow.Workflow, error) {
	wfs, err := issue.Workflows(s.st.WorkflowRepo())
	if err != nil {
		return nil, err
	}
	for _, w := range wfs {
		s.visible(ctx, w)
	}
	return wfs, nil
}

// Views — все процессы: по умолчанию первым, дальше по имени.
func (s *WorkflowService) Views(ctx context.Context) ([]WorkflowView, error) {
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

// List — процессы без справочников (словари клиентов).
func (s *WorkflowService) List(ctx context.Context) ([]WorkflowDTO, error) {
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

// Get — один процесс; администратору — с числом карточек в каждом статусе.
func (s *WorkflowService) Get(ctx context.Context, id int64) (*WorkflowView, error) {
	w, err := issue.LoadWorkflow(s.st.WorkflowRepo(), id)
	if err != nil {
		return nil, err
	}
	v := workflowView(s.visible(ctx, w))
	if !store.IsAdmin(ctx) {
		return &v, nil
	}
	r := s.st.WorkflowRepo()
	if v.Counts, err = r.StatusCounts(id, false); err != nil {
		return nil, err
	}
	if v.ArchivedCounts, err = r.StatusCounts(id, true); err != nil {
		return nil, err
	}
	return &v, nil
}

// ForProject — процесс проекта; "" — процесс задач без проекта.
func (s *WorkflowService) ForProject(ctx context.Context, project string) (*WorkflowView, error) {
	w, err := issue.WorkflowOf(s.st.WorkflowRepo(), project)
	if err != nil {
		return nil, err
	}
	v := workflowView(s.visible(ctx, w))
	return &v, nil
}

// AllStatuses — статусы всех процессов: один ключ с одной категорией — одна запись.
func (s *WorkflowService) AllStatuses(ctx context.Context) ([]StatusInfo, error) {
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
func (s *WorkflowService) StatusNames(project, lang string) i18n.Names {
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
func (s *WorkflowService) DefaultRoles() (string, workflow.StatusRoles, error) {
	w, err := issue.WorkflowOf(s.st.WorkflowRepo(), "")
	if err != nil {
		return "", workflow.StatusRoles{}, err
	}
	return w.Name, w.Roles(), nil
}

// Model и ProjectModel — модели только страницам, в которых ещё живут правила процесса (доска, задача, планирование);
// остальным адаптерам — DTO.

func (s *WorkflowService) Model(ctx context.Context, id int64) (*workflow.Workflow, error) {
	w, err := issue.LoadWorkflow(s.st.WorkflowRepo(), id)
	return s.visible(ctx, w), err
}

func (s *WorkflowService) ProjectModel(ctx context.Context, project string) (*workflow.Workflow, error) {
	w, err := issue.WorkflowOf(s.st.WorkflowRepo(), project)
	return s.visible(ctx, w), err
}

// Create — новый процесс; наружу — перечитанный DTO.
func (s *WorkflowService) Create(ctx context.Context, in store.WorkflowInput) (*WorkflowView, error) {
	id, err := issue.CreateWorkflow(ctx, s.st.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	w, err := issue.LoadWorkflow(s.st.WorkflowRepo(), id)
	if err != nil {
		return nil, err
	}
	v := workflowView(w)
	return &v, nil
}

func (s *WorkflowService) Save(ctx context.Context, id int64, in store.WorkflowInput) (*store.Plan, error) {
	return issue.SaveWorkflow(ctx, s.st.AdminRepo(), id, in)
}

func (s *WorkflowService) Delete(ctx context.Context, id int64, author string) error {
	return issue.DeleteWorkflow(ctx, s.st.AdminRepo(), id, author)
}

// SetProject — смена процесса проекта (с предпросмотром и переездом карточек).
func (s *WorkflowService) SetProject(ctx context.Context, key string, in store.ProjectWorkflowInput) (*store.Plan, error) {
	return issue.SetProjectWorkflow(ctx, s.st.AdminRepo(), key, in)
}
