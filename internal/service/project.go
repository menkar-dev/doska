package service

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type ProjectService struct {
	repo  issue.ProjectRepo
	units issue.AdminRepo
	acl   Access
	// whether the project has extensions on
	extended func(ctx context.Context, project string) (bool, error)

	MaxColumns int // of a simple project
}

func NewProjectService(repo issue.ProjectRepo, units issue.AdminRepo, acl Access) *ProjectService {
	return &ProjectService{repo: repo, units: units, acl: acl, MaxColumns: issue.DefaultMaxColumns}
}

func (s *Service) Projects() *ProjectService { return s.projects }

func (s *ProjectService) canSee(ctx context.Context) func(string) bool {
	return func(k string) bool { return s.acl.CanSee(ctx, k) }
}

func (s *ProjectService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

func (s *ProjectService) requireAdminister(ctx context.Context, key string) error {
	return s.acl.Writer(ctx).Require(issue.PermAdminister, key)
}

func (s *ProjectService) List(ctx context.Context, includeArchived bool) ([]*ProjectDTO, error) {
	all, err := s.repo.Projects(ctx, includeArchived)
	if err != nil {
		return nil, err
	}
	return projectDTOs(issue.VisibleProjects(all, s.canSee(ctx))), nil
}

// скрытый отвечает как отсутствующий
func (s *ProjectService) Get(ctx context.Context, key string) (*ProjectDTO, error) {
	p, err := issue.LoadVisibleProject(ctx, s.repo, key, s.canSee(ctx))
	return projectDTO(p), err
}

func (s *ProjectService) BoardSettings(ctx context.Context, project string) (BoardCfgDTO, error) {
	c, err := issue.BoardSettingsOf(ctx, s.repo, project, s.canSee(ctx))
	return boardCfgDTO(c), err
}

// у скрытого проекта настройки нет, как у отсутствующего
func (s *ProjectService) boardRecs(ctx context.Context, project string) (map[string]issue.BoardRec, error) {
	recs, err := s.repo.BoardRecs(ctx)
	if project != "" && !s.acl.CanSee(ctx, project) {
		delete(recs, project)
	}
	return recs, err
}

// visible — проекты, которые видит читающий
func (s *ProjectService) BoardBacklogShown(ctx context.Context, project string, visible []*ProjectDTO) bool {
	recs, err := s.boardRecs(ctx, project)
	if err != nil {
		return true
	}
	return issue.BacklogShown(recs, project, projectKeys(visible))
}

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

func (s *ProjectService) Checklists(ctx context.Context, project string) (map[string]ChecklistViewDTO, error) {
	v, err := issue.ChecklistsOf(ctx, s.repo, project, s.canSee(ctx))
	return checklistViewDTOs(v), err
}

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
	// switching moves cards and shows a plan first, so it is not an edit of a field
	if in.Mode != "" {
		return nil, i18n.Invalid("err.project.mode_patch")
	}
	if err := issue.UpdateProject(ctx, s.units, key, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

// SetMode switches the project between the simple and the full mode; with DryRun only the plan.
func (s *ProjectService) SetMode(ctx context.Context, key string, in ModeInputDTO) (*ModePlanDTO, error) {
	if err := s.requireAdminister(ctx, key); err != nil {
		return nil, err
	}
	// rules of extensions sleep in the simple mode, and a rule is not switched off by whom it restrains
	if strings.TrimSpace(in.Mode) == issue.ModeSimple && s.extended != nil && !isPerson(ctx) {
		on, err := s.extended(ctx, key)
		if err != nil {
			return nil, err
		}
		if on {
			return nil, i18n.Forbidden("err.project.mode_person")
		}
	}
	m := in.model()
	m.KeepRules = !s.acl.IsAdmin(ctx)
	p, err := issue.SetProjectMode(ctx, s.units, key, m)
	return modePlanDTO(p), err
}

func (s *ProjectService) AddColumn(ctx context.Context, project string, in ColumnInputDTO) (*ColumnsDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return nil, err
	}
	w, err := issue.AddColumn(ctx, s.units, project, in.model(), s.MaxColumns)
	return columnsDTO(project, w), err
}

func (s *ProjectService) UpdateColumn(ctx context.Context, project, key string, in ColumnInputDTO) (*ColumnsDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return nil, err
	}
	w, err := issue.UpdateColumn(ctx, s.units, project, key, in.model())
	return columnsDTO(project, w), err
}

func (s *ProjectService) RemoveColumn(ctx context.Context, project, key, to, author string) (*ColumnsDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return nil, err
	}
	w, err := issue.RemoveColumn(ctx, s.units, project, key, to, author)
	return columnsDTO(project, w), err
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

func (s *ProjectService) SetChecklists(ctx context.Context, project string, in map[string]ChecklistCfgDTO, author string) (map[string]ChecklistViewDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return nil, err
	}
	// a rule is not loosened by whom it restrains
	v, err := issue.SetChecklists(ctx, s.units, project, checklistCfgs(in), isPerson(ctx), author)
	return checklistViewDTOs(v), err
}

// BoardColumns is the saved choice; none for a hidden or unknown project.
func (s *ProjectService) BoardColumns(ctx context.Context, project string) ([]issue.BoardColumn, error) {
	if !s.acl.CanSee(ctx, project) {
		return nil, nil
	}
	return s.repo.BoardColumns(ctx, project)
}

// columns: nil — unchanged, empty — back to the default board
func (s *ProjectService) SetBoardSettings(ctx context.Context, project string, show, collapse *bool, columns *[]BoardColumnDTO, author string) (BoardCfgDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return BoardCfgDTO{}, err
	}
	c, err := issue.SetBoardSettings(ctx, s.units, project, boardPatch(show, collapse, columns), author)
	return boardCfgDTO(c), err
}
