package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

type WorkflowService struct {
	repo  issue.WorkflowRepo
	units issue.AdminRepo
	acl   Access
}

func NewWorkflowService(repo issue.WorkflowRepo, units issue.AdminRepo, acl Access) *WorkflowService {
	return &WorkflowService{repo: repo, units: units, acl: acl}
}

func (s *Service) Workflows() *WorkflowService { return s.workflows }

func (s *WorkflowService) visible(ctx context.Context, w *workflow.Workflow) *workflow.Workflow {
	return issue.OnlyVisible(w, s.acl.IsAdmin(ctx), func(k string) bool { return s.acl.CanSee(ctx, k) })
}

// с видимыми читающему проектами и ничьих
func (s *WorkflowService) workflows(ctx context.Context) ([]*workflow.Workflow, error) {
	wfs, err := issue.Workflows(ctx, s.repo)
	if err != nil {
		return nil, err
	}
	out := wfs[:0]
	for _, w := range wfs {
		// private columns follow their project; those a project does not work by now are not listed
		if w.Project != "" && (len(w.Projects) == 0 || !s.acl.CanSee(ctx, w.Project)) {
			continue
		}
		v := s.visible(ctx, w)
		// процесс только чужих проектов участнику не показывается: его статусы выдали бы проект
		if len(w.Projects) > 0 && len(v.Projects) == 0 {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *WorkflowService) Models(ctx context.Context) ([]*workflow.Workflow, error) {
	return s.workflows(ctx)
}

func (s *WorkflowService) Views(ctx context.Context) ([]WorkflowView, error) {
	wfs, err := s.workflows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WorkflowView, len(wfs))
	for i, w := range wfs {
		out[i] = workflowView(w)
		if out[i].KeptFor, err = s.keptFor(ctx, w.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Shared are the workflows one chooses from: a project's private columns are not among them.
func (s *WorkflowService) Shared(ctx context.Context) ([]WorkflowView, error) {
	all, err := s.Views(ctx)
	out := []WorkflowView{}
	for _, v := range all {
		if v.Project == "" {
			out = append(out, v)
		}
	}
	return out, err
}

func (s *WorkflowService) keptFor(ctx context.Context, id int64) ([]string, error) {
	all, err := s.repo.RememberedBy(ctx, id)
	var out []string
	for _, k := range all {
		if s.acl.CanSee(ctx, k) {
			out = append(out, k)
		}
	}
	return out, err
}

// только администратору, остальным nil
func (s *WorkflowService) AdminViews(ctx context.Context) []WorkflowView {
	if !s.acl.IsAdmin(ctx) {
		return nil
	}
	v, _ := s.Shared(ctx)
	return v
}

// без справочников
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

// администратору — с числом карточек в каждом статусе
func (s *WorkflowService) Get(ctx context.Context, id int64) (*WorkflowView, error) {
	w, err := issue.LoadWorkflow(ctx, s.repo, id)
	if err != nil {
		return nil, err
	}
	vw := s.visible(ctx, w)
	if len(w.Projects) > 0 && len(vw.Projects) == 0 || w.Project != "" && !s.acl.CanSee(ctx, w.Project) {
		return nil, i18n.NotFound("err.nf.workflow", id)
	}
	v := workflowView(vw)
	if v.KeptFor, err = s.keptFor(ctx, id); err != nil {
		return nil, err
	}
	if !s.acl.IsAdmin(ctx) {
		return &v, nil
	}
	if v.Counts, err = s.repo.StatusCounts(ctx, id, false); err != nil {
		return nil, err
	}
	if v.ArchivedCounts, err = s.repo.StatusCounts(ctx, id, true); err != nil {
		return nil, err
	}
	return &v, nil
}

// "" — процесс задач без проекта; скрытый проект отвечает как отсутствующий
func (s *WorkflowService) ofProject(ctx context.Context, project string) (*workflow.Workflow, error) {
	if project != "" && !s.acl.CanSee(ctx, project) {
		return nil, i18n.NotFound("err.nf.project", project)
	}
	return issue.WorkflowOf(ctx, s.repo, project)
}

func (s *WorkflowService) ForProject(ctx context.Context, project string) (*WorkflowView, error) {
	w, err := s.ofProject(ctx, project)
	if err != nil {
		return nil, err
	}
	v := workflowView(s.visible(ctx, w))
	return &v, nil
}

// один ключ с одной категорией — одна запись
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

// PageModel is the workflow whose words a page speaks: the project's, or the default one for "", an unknown or a hidden
// project. nil when there is none.
func (s *WorkflowService) PageModel(ctx context.Context, project string) *workflow.Workflow {
	w, err := s.ofProject(ctx, project)
	if err != nil && project != "" {
		w, err = s.ofProject(ctx, "")
	}
	if err != nil {
		return nil
	}
	return w
}

func (s *WorkflowService) StatusNames(ctx context.Context, project, lang string) i18n.Names {
	return workflow.NamesOfWorkflow(s.PageModel(ctx, project), lang)
}

func (s *WorkflowService) DefaultRoles(ctx context.Context) (string, workflow.StatusRoles, error) {
	w, err := issue.WorkflowOf(ctx, s.repo, "")
	if err != nil {
		return "", workflow.StatusRoles{}, err
	}
	return w.Name, w.Roles(), nil
}

// только для страниц, где ещё живут правила процесса; остальным — DTO

func (s *WorkflowService) Model(ctx context.Context, id int64) (*workflow.Workflow, error) {
	w, err := issue.LoadWorkflow(ctx, s.repo, id)
	return s.visible(ctx, w), err
}

func (s *WorkflowService) ProjectModel(ctx context.Context, project string) (*workflow.Workflow, error) {
	w, err := s.ofProject(ctx, project)
	return s.visible(ctx, w), err
}

func (s *WorkflowService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

func (s *WorkflowService) Create(ctx context.Context, in WorkflowInputDTO) (*WorkflowView, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := issue.CreateWorkflow(ctx, s.repo, s.units, in.model())
	if err != nil {
		return nil, err
	}
	w, err := issue.LoadWorkflow(ctx, s.repo, id)
	if err != nil {
		return nil, err
	}
	v := workflowView(w)
	return &v, nil
}

// план отдаётся и вместе с отказом
func (s *WorkflowService) Save(ctx context.Context, id int64, in WorkflowInputDTO) (*WorkflowPlanDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := issue.SaveWorkflow(ctx, s.repo, s.units, id, in.model())
	return planDTO(p), err
}

func (s *WorkflowService) Delete(ctx context.Context, id int64, author string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteWorkflow(ctx, s.units, id, author)
}

func (s *WorkflowService) SetProject(ctx context.Context, key string, in ProjectWorkflowInputDTO) (*WorkflowPlanDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := issue.SetProjectWorkflow(ctx, s.repo, s.units, key, in.model())
	return planDTO(p), err
}
