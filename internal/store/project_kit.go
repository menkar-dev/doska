//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Проекты и их настройки для тестов хранилища: прод идёт через service.ProjectService. Права и видимость
// проверяет сервис, здесь тот же отказ и тот же фильтр, что у него.

type (
	Project      = issue.Project
	ProjectInput = issue.ProjectInput
	BoardCfg     = issue.BoardCfg
)

func (s *Store) Projects(ctx context.Context, includeArchived bool) ([]*Project, error) {
	all, err := s.ProjectRepo().Projects(ctx, includeArchived)
	if err != nil {
		return nil, err
	}
	return issue.VisibleProjects(all, func(k string) bool { return canSee(ctx, k) }), nil
}

func (s *Store) Project(ctx context.Context, key string) (*Project, error) {
	return issue.LoadVisibleProject(ctx, s.ProjectRepo(), key, func(k string) bool { return canSee(ctx, k) })
}

func (s *Store) CreateProject(ctx context.Context, in ProjectInput) (*Project, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	key, err := issue.CreateProject(ctx, s.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) UpdateProject(ctx context.Context, key string, in ProjectInput) (*Project, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UpdateProject(ctx, s.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) ArchiveProject(ctx context.Context, key string, confirm bool, author string) (*Project, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.ArchiveProject(ctx, s.AdminRepo(), key, confirm, author); err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) UnarchiveProject(ctx context.Context, key, author string) (*Project, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UnarchiveProject(ctx, s.AdminRepo(), key, author); err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) DeleteProject(ctx context.Context, key string, confirmTasks int, author string) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteProject(ctx, s.ProjectRepo(), s.AdminRepo(), key, confirmTasks, author)
}

func (s *Store) SetChecklists(ctx context.Context, project string, in map[string]ChecklistCfg, author string) (map[string]ChecklistView, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return issue.SetChecklists(ctx, s.AdminRepo(), project, in, author)
}

func (s *Store) SetBoardSettings(ctx context.Context, project string, show, collapse *bool, author string) (BoardCfg, error) {
	if err := RequireAdmin(ctx); err != nil {
		return BoardCfg{}, err
	}
	return issue.SetBoardSettings(ctx, s.AdminRepo(), project, show, collapse, author)
}

// Checklists — настройка обоих списков проекта.
func (s *Store) Checklists(ctx context.Context, project string) (map[string]ChecklistView, error) {
	return issue.ChecklistsOf(ctx, s.ProjectRepo(), project, func(k string) bool { return canSee(ctx, k) })
}

// BoardSettings — настройка доски одного проекта.
func (s *Store) BoardSettings(ctx context.Context, project string) (BoardCfg, error) {
	return issue.BoardSettingsOf(ctx, s.ProjectRepo(), project, func(k string) bool { return canSee(ctx, k) })
}

func projectKeys(ps []*Project) []string {
	keys := make([]string, len(ps))
	for i, p := range ps {
		keys[i] = p.Key
	}
	return keys
}

func (s *Store) BoardBacklogShown(ctx context.Context, project string, visible []*Project) bool {
	recs, err := s.ProjectRepo().BoardRecs(ctx)
	if err != nil {
		return true
	}
	return issue.BacklogShown(recs, project, projectKeys(visible))
}

func (s *Store) GroupsCollapsed(ctx context.Context, project string, visible []*Project) bool {
	recs, err := s.ProjectRepo().BoardRecs(ctx)
	if err != nil {
		return false
	}
	return issue.GroupsCollapsed(recs, project, projectKeys(visible))
}
