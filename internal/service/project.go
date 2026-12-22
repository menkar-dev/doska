package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// ProjectService — сценарии проектов и их настроек (доска, чеклисты) над портами.
type ProjectService struct {
	repo  issue.ProjectRepo // чтения вне транзакции
	units issue.AdminRepo   // граница транзакции записей
	acl   Access
}

func NewProjectService(repo issue.ProjectRepo, units issue.AdminRepo, acl Access) *ProjectService {
	return &ProjectService{repo: repo, units: units, acl: acl}
}

func (s *Service) Projects() *ProjectService { return s.projects }

func (s *ProjectService) canSee(ctx context.Context) func(string) bool {
	return func(k string) bool { return s.acl.CanSee(ctx, k) }
}

func (s *ProjectService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// requireAdminister — настройки проекта: право administer в нём.
func (s *ProjectService) requireAdminister(ctx context.Context, key string) error {
	return s.acl.Writer(ctx).Require(issue.PermAdminister, key)
}

// List — проекты, которые читающий видит: живые по ключу, потом архивные (если includeArchived).
func (s *ProjectService) List(ctx context.Context, includeArchived bool) ([]*ProjectDTO, error) {
	all, err := s.repo.Projects(ctx, includeArchived)
	if err != nil {
		return nil, err
	}
	return projectDTOs(issue.VisibleProjects(all, s.canSee(ctx))), nil
}

// Get — проект по ключу; скрытый от читающего отвечает как отсутствующий.
func (s *ProjectService) Get(ctx context.Context, key string) (*ProjectDTO, error) {
	p, err := issue.LoadVisibleProject(ctx, s.repo, key, s.canSee(ctx))
	return projectDTO(p), err
}

// BoardSettings — настройка доски проекта.
func (s *ProjectService) BoardSettings(ctx context.Context, project string) (BoardCfgDTO, error) {
	c, err := issue.BoardSettingsOf(ctx, s.repo, project, s.canSee(ctx))
	return boardCfgDTO(c), err
}

// boardRecs — настройки досок; у проекта, скрытого от читающего, настройки нет, как у отсутствующего.
func (s *ProjectService) boardRecs(ctx context.Context, project string) (map[string]issue.BoardRec, error) {
	recs, err := s.repo.BoardRecs(ctx)
	if project != "" && !s.acl.CanSee(ctx, project) {
		delete(recs, project)
	}
	return recs, err
}

// BoardBacklogShown — показывать ли панель Backlog: visible — проекты, которые видит читающий.
func (s *ProjectService) BoardBacklogShown(ctx context.Context, project string, visible []*ProjectDTO) bool {
	recs, err := s.boardRecs(ctx, project)
	if err != nil {
		return true
	}
	return issue.BacklogShown(recs, project, projectKeys(visible))
}

// GroupsCollapsed — свёрнуты ли группы списков по умолчанию.
func (s *ProjectService) GroupsCollapsed(ctx context.Context, project string, visible []*ProjectDTO) bool {
	recs, err := s.boardRecs(ctx, project)
	if err != nil {
		return false
	}
	return issue.GroupsCollapsed(recs, project, projectKeys(visible))
}

func projectKeys(ps []*ProjectDTO) []string {
	keys := make([]string, len(ps))
	for i, p := range ps {
		keys[i] = p.Key
	}
	return keys
}

// Checklists — настройка обоих списков проекта.
func (s *ProjectService) Checklists(ctx context.Context, project string) (map[string]ChecklistViewDTO, error) {
	v, err := issue.ChecklistsOf(ctx, s.repo, project, s.canSee(ctx))
	return checklistViewDTOs(v), err
}

// Create — новый проект; наружу — перечитанный DTO.
func (s *ProjectService) Create(ctx context.Context, in ProjectInputDTO) (*ProjectDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	key, err := issue.CreateProject(ctx, s.units, in.model())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

func (s *ProjectService) Update(ctx context.Context, key string, in ProjectInputDTO) (*ProjectDTO, error) {
	if err := s.requireAdminister(ctx, key); err != nil {
		return nil, err
	}
	if err := issue.UpdateProject(ctx, s.units, key, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

func (s *ProjectService) Archive(ctx context.Context, key string, confirm bool, author string) (*ProjectDTO, error) {
	if err := s.requireAdminister(ctx, key); err != nil {
		return nil, err
	}
	if err := issue.ArchiveProject(ctx, s.units, key, confirm, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

func (s *ProjectService) Unarchive(ctx context.Context, key, author string) (*ProjectDTO, error) {
	if err := s.requireAdminister(ctx, key); err != nil {
		return nil, err
	}
	if err := issue.UnarchiveProject(ctx, s.units, key, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

func (s *ProjectService) Delete(ctx context.Context, key string, confirmTasks int, author string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteProject(ctx, s.repo, s.units, key, confirmTasks, author)
}

// SetChecklists — заменяет настройку перечисленных списков проекта; неупомянутые остаются как были.
func (s *ProjectService) SetChecklists(ctx context.Context, project string, in map[string]ChecklistCfgDTO, author string) (map[string]ChecklistViewDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return nil, err
	}
	v, err := issue.SetChecklists(ctx, s.units, project, checklistCfgs(in), author)
	return checklistViewDTOs(v), err
}

// SetBoardSettings — меняет присланные поля настройки доски проекта.
func (s *ProjectService) SetBoardSettings(ctx context.Context, project string, show, collapse *bool, author string) (BoardCfgDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return BoardCfgDTO{}, err
	}
	c, err := issue.SetBoardSettings(ctx, s.units, project, show, collapse, author)
	return boardCfgDTO(c), err
}
