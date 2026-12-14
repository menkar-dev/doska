//go:build !prod

package store

import (
	"context"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Настройки доски для тестов хранилища: прод идёт через service.

func (s *Store) CreateVersion(ctx context.Context, project string, in VersionInput) (*Version, error) {
	id, err := issue.CreateVersion(ctx, s.AdminRepo(), project, in)
	if err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

func (s *Store) UpdateVersion(ctx context.Context, id int64, in VersionInput) (*Version, error) {
	if err := issue.UpdateVersion(ctx, s.AdminRepo(), id, in); err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

func (s *Store) ReleaseVersion(ctx context.Context, id int64, in ReleaseInput) (*ReleaseResult, error) {
	res, err := issue.ReleaseVersion(ctx, s.AdminRepo(), id, in)
	if err != nil {
		return nil, err
	}
	if res.Version, err = s.Version(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) UnreleaseVersion(ctx context.Context, id int64, author string) (*Version, error) {
	if err := issue.UnreleaseVersion(ctx, s.AdminRepo(), id, author); err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

func (s *Store) DeleteVersion(ctx context.Context, id int64, confirm int, author string) error {
	return issue.DeleteVersion(ctx, s.AdminRepo(), id, confirm, author)
}

func (s *Store) CreateFilter(ctx context.Context, in FilterInput) (*SavedFilter, error) {
	id, err := issue.CreateFilter(ctx, s.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.FilterByRef(ctx, strconv.FormatInt(id, 10))
}

func (s *Store) UpdateFilter(ctx context.Context, id int64, in FilterInput, anyAuthor bool) (*SavedFilter, error) {
	if err := issue.UpdateFilter(ctx, s.AdminRepo(), id, in, anyAuthor); err != nil {
		return nil, err
	}
	return s.FilterByRef(ctx, strconv.FormatInt(id, 10))
}

func (s *Store) DeleteFilter(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return issue.DeleteFilter(ctx, s.AdminRepo(), id, author, anyAuthor)
}

func (s *Store) CreateProject(ctx context.Context, in ProjectInput) (*Project, error) {
	key, err := issue.CreateProject(ctx, s.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) UpdateProject(ctx context.Context, key string, in ProjectInput) (*Project, error) {
	if err := issue.UpdateProject(ctx, s.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) ArchiveProject(ctx context.Context, key string, confirm bool, author string) (*Project, error) {
	if err := issue.ArchiveProject(ctx, s.AdminRepo(), key, confirm, author); err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) UnarchiveProject(ctx context.Context, key, author string) (*Project, error) {
	if err := issue.UnarchiveProject(ctx, s.AdminRepo(), key, author); err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) DeleteProject(ctx context.Context, key string, confirmTasks int, author string) error {
	return issue.DeleteProject(ctx, s.AdminRepo(), key, confirmTasks, author)
}

// Обёртки процессов — набор тестов: права проверяет сервис, здесь тот же отказ, что у него.
func (s *Store) CreateWorkflow(ctx context.Context, in WorkflowInput) (*workflow.Workflow, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := issue.CreateWorkflow(ctx, s.WorkflowRepo(), s.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return issue.LoadWorkflow(ctx, s.WorkflowRepo(), id)
}

func (s *Store) SaveWorkflow(ctx context.Context, id int64, in WorkflowInput) (*issue.WorkflowPlan, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return issue.SaveWorkflow(ctx, s.WorkflowRepo(), s.AdminRepo(), id, in)
}

func (s *Store) DeleteWorkflow(ctx context.Context, id int64, author string) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteWorkflow(ctx, s.AdminRepo(), id, author)
}

func (s *Store) SetProjectWorkflow(ctx context.Context, key string, in ProjectWorkflowInput) (*issue.WorkflowPlan, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return issue.SetProjectWorkflow(ctx, s.WorkflowRepo(), s.AdminRepo(), key, in)
}

func (s *Store) CreateLabel(ctx context.Context, in LabelInput) (*Label, error) {
	key, err := issue.CreateLabel(ctx, s.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.Label(ctx, key)
}

func (s *Store) UpdateLabel(ctx context.Context, key string, in LabelInput) (*Label, error) {
	if err := issue.UpdateLabel(ctx, s.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.Label(ctx, key)
}

func (s *Store) MergeLabel(ctx context.Context, from, into, author string) (*Label, error) {
	skipped, err := issue.MergeLabel(ctx, s.AdminRepo(), from, into, author)
	if err != nil {
		return nil, err
	}
	l, err := s.Label(ctx, into)
	if l != nil {
		l.Skipped = skipped
	}
	return l, err
}

func (s *Store) DeleteLabel(ctx context.Context, key string, confirm int, author string) (int, error) {
	return issue.DeleteLabel(ctx, s.AdminRepo(), key, confirm, author)
}

func (s *Store) SetChecklists(ctx context.Context, project string, in map[string]ChecklistCfg, author string) (map[string]ChecklistView, error) {
	return issue.SetChecklists(ctx, s.AdminRepo(), project, in, author)
}

func (s *Store) SetBoardSettings(ctx context.Context, project string, show, collapse *bool, author string) (BoardCfg, error) {
	return issue.SetBoardSettings(ctx, s.AdminRepo(), project, show, collapse, author)
}

// VersionRef — номер версии по номеру или по имени в проекте.
func (s *Store) VersionRef(ctx context.Context, project, ref string) (int64, error) {
	return issue.VersionRef(ctx, s.AdminRepo().Reads(), func(id int64) error {
		_, err := s.Version(ctx, id)
		return err
	}, project, ref)
}

// NextVersion — ближайшая невыпущенная версия проекта после v.
func (s *Store) NextVersion(_ Querier, v *Version) (*Version, error) {
	ctx := context.Background()
	open, err := s.OpenVersions(ctx, v.Project, v.ID)
	return issue.NextVersion(open, v), err
}
