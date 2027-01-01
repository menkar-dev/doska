package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type QuickService struct {
	repo  issue.QuickRepo
	proj  issue.ProjectReader
	units issue.AdminRepo
	acl   Access
}

func NewQuickService(repo issue.QuickRepo, proj issue.ProjectReader, units issue.AdminRepo, acl Access) *QuickService {
	return &QuickService{repo: repo, proj: proj, units: units, acl: acl}
}

func (s *Service) QuickFilters() *QuickService { return s.quick }

func (s *QuickService) visibleProject(ctx context.Context, key string) error {
	_, found, err := s.proj.ProjectState(ctx, key)
	if err != nil {
		return err
	}
	if !found || !s.acl.CanSee(ctx, key) {
		return i18n.NotFound("err.nf.project", key)
	}
	return nil
}

// Scopes come in order; one pass checks the visibility of all.
func (s *QuickService) dtos(ctx context.Context, b *issue.QuickBook, projects ...string) ([]QuickDTO, error) {
	var all []*issue.QuickFilter
	pos := map[int64]int{}
	for _, p := range projects {
		for i, f := range b.List(p) {
			pos[f.ID] = i
			all = append(all, f)
		}
	}
	fs, err := s.repo.VisibleQuick(ctx, all)
	if err != nil {
		return nil, err
	}
	out := make([]QuickDTO, 0, len(fs))
	for _, f := range fs {
		out = append(out, QuickDTO{ID: f.ID, Project: f.Project, Name: f.Name, Description: f.Description,
			JQL: s.repo.ShowJQL(ctx, f.JQL), Position: pos[f.ID], stored: f.JQL})
	}
	return out, nil
}

// An empty project lists only the shared ones.
func (s *QuickService) List(ctx context.Context, project string) ([]QuickDTO, error) {
	if project != "" {
		if err := s.visibleProject(ctx, project); err != nil {
			return nil, err
		}
	}
	b, err := s.repo.QuickBook(ctx)
	if err != nil {
		return nil, err
	}
	return s.dtos(ctx, b, project)
}

// Shared buttons first, then the project's; a hidden or unknown project adds none.
func (s *QuickService) Board(ctx context.Context, project string) ([]QuickDTO, error) {
	b, err := s.repo.QuickBook(ctx)
	if err != nil {
		return nil, err
	}
	scopes := []string{""}
	if project != "" && s.acl.CanSee(ctx, project) {
		scopes = append(scopes, project)
	}
	return s.dtos(ctx, b, scopes...)
}

func (s *QuickService) require(ctx context.Context, project string) error {
	if project == "" {
		return RequireAdmin(ctx)
	}
	if err := s.visibleProject(ctx, project); err != nil {
		return err
	}
	return s.acl.Writer(ctx).Require(issue.PermAdminister, project)
}

func (s *QuickService) one(ctx context.Context, project string, id int64) (*QuickDTO, error) {
	all, err := s.List(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, f := range all {
		if f.ID == id {
			return &f, nil
		}
	}
	return nil, i18n.NotFound("err.nf.quick_filter", id)
}

func (s *QuickService) Create(ctx context.Context, project string, in QuickInputDTO) (*QuickDTO, error) {
	if err := s.require(ctx, project); err != nil {
		return nil, err
	}
	id, err := issue.CreateQuick(ctx, s.units, project, in.model())
	if err != nil {
		return nil, err
	}
	return s.one(ctx, project, id)
}

// A filter of an invisible project answers like a missing one.
func (s *QuickService) scopeOf(ctx context.Context, id int64) (string, error) {
	project, err := issue.QuickScopeOf(ctx, s.repo, id)
	if err != nil {
		return "", err
	}
	if project != "" && !s.acl.CanSee(ctx, project) {
		return "", i18n.NotFound("err.nf.quick_filter", id)
	}
	if err := s.require(ctx, project); err != nil {
		return "", err
	}
	// A filter the writer cannot see is missing for them.
	_, err = s.one(ctx, project, id)
	return project, err
}

func (s *QuickService) Update(ctx context.Context, id int64, in QuickInputDTO) (*QuickDTO, error) {
	project, err := s.scopeOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := issue.UpdateQuick(ctx, s.units, project, id, in.model()); err != nil {
		return nil, err
	}
	return s.one(ctx, project, id)
}

func (s *QuickService) Delete(ctx context.Context, id int64, author string) error {
	project, err := s.scopeOf(ctx, id)
	if err != nil {
		return err
	}
	return issue.DeleteQuick(ctx, s.units, project, id, author)
}
