package service

import (
	"context"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Настройки доски: сценарии — в internal/issue, здесь они гонятся над хранилищем и после записи читается
// то, что увидит вызывающий.

func (s *Service) CreateProject(ctx context.Context, in store.ProjectInput) (*store.Project, error) {
	key, err := issue.CreateProject(ctx, s.st.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.Project(ctx, key)
}

func (s *Service) UpdateProject(ctx context.Context, key string, in store.ProjectInput) (*store.Project, error) {
	if err := issue.UpdateProject(ctx, s.st.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.st.Project(ctx, key)
}

func (s *Service) ArchiveProject(ctx context.Context, key string, confirm bool, author string) (*store.Project, error) {
	if err := issue.ArchiveProject(ctx, s.st.AdminRepo(), key, confirm, author); err != nil {
		return nil, err
	}
	return s.st.Project(ctx, key)
}

func (s *Service) UnarchiveProject(ctx context.Context, key, author string) (*store.Project, error) {
	if err := issue.UnarchiveProject(ctx, s.st.AdminRepo(), key, author); err != nil {
		return nil, err
	}
	return s.st.Project(ctx, key)
}

func (s *Service) DeleteProject(ctx context.Context, key string, confirmTasks int, author string) error {
	return issue.DeleteProject(ctx, s.st.AdminRepo(), key, confirmTasks, author)
}

func (s *Service) CreateWorkflow(ctx context.Context, in store.WorkflowInput) (*workflow.Workflow, error) {
	id, err := issue.CreateWorkflow(ctx, s.st.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return store.LoadWorkflow(s.st.DB, id)
}

func (s *Service) SaveWorkflow(ctx context.Context, id int64, in store.WorkflowInput) (*store.Plan, error) {
	return issue.SaveWorkflow(ctx, s.st.AdminRepo(), id, in)
}

func (s *Service) DeleteWorkflow(ctx context.Context, id int64, author string) error {
	return issue.DeleteWorkflow(ctx, s.st.AdminRepo(), id, author)
}

func (s *Service) SetProjectWorkflow(ctx context.Context, key string, in store.ProjectWorkflowInput) (*store.Plan, error) {
	return issue.SetProjectWorkflow(ctx, s.st.AdminRepo(), key, in)
}

func (s *Service) CreateLabel(ctx context.Context, in store.LabelInput) (*store.Label, error) {
	key, err := issue.CreateLabel(ctx, s.st.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.Label(ctx, key)
}

func (s *Service) UpdateLabel(ctx context.Context, key string, in store.LabelInput) (*store.Label, error) {
	if err := issue.UpdateLabel(ctx, s.st.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.st.Label(ctx, key)
}

func (s *Service) MergeLabel(ctx context.Context, from, into, author string) (*store.Label, error) {
	skipped, err := issue.MergeLabel(ctx, s.st.AdminRepo(), from, into, author)
	if err != nil {
		return nil, err
	}
	l, err := s.st.Label(ctx, into)
	if l != nil {
		l.Skipped = skipped
	}
	return l, err
}

func (s *Service) DeleteLabel(ctx context.Context, key string, confirm int, author string) (skipped int, err error) {
	return issue.DeleteLabel(ctx, s.st.AdminRepo(), key, confirm, author)
}

func (s *Service) SetChecklists(ctx context.Context, project string, in map[string]store.ChecklistCfg, author string) (map[string]store.ChecklistView, error) {
	return issue.SetChecklists(ctx, s.st.AdminRepo(), project, in, author)
}

func (s *Service) SetBoardSettings(ctx context.Context, project string, c store.BoardCfg, author string) (store.BoardCfg, error) {
	if err := issue.SetBoardSettings(ctx, s.st.AdminRepo(), project, c, author); err != nil {
		return store.BoardCfg{}, err
	}
	return c, nil
}

func (s *Service) CreateVersion(ctx context.Context, project string, in store.VersionInput) (*store.Version, error) {
	id, err := issue.CreateVersion(ctx, s.st.AdminRepo(), project, in)
	if err != nil {
		return nil, err
	}
	return s.st.Version(ctx, id)
}

func (s *Service) UpdateVersion(ctx context.Context, id int64, in store.VersionInput) (*store.Version, error) {
	if err := issue.UpdateVersion(ctx, s.st.AdminRepo(), id, in); err != nil {
		return nil, err
	}
	return s.st.Version(ctx, id)
}

func (s *Service) ReleaseVersion(ctx context.Context, id int64, in store.ReleaseInput) (*store.ReleaseResult, error) {
	res, err := issue.ReleaseVersion(ctx, s.st.AdminRepo(), id, in)
	if err != nil {
		return nil, err
	}
	if res.Version, err = s.st.Version(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Service) UnreleaseVersion(ctx context.Context, id int64, author string) (*store.Version, error) {
	if err := issue.UnreleaseVersion(ctx, s.st.AdminRepo(), id, author); err != nil {
		return nil, err
	}
	return s.st.Version(ctx, id)
}

func (s *Service) DeleteVersion(ctx context.Context, id int64, confirm int, author string) error {
	return issue.DeleteVersion(ctx, s.st.AdminRepo(), id, confirm, author)
}

// VersionRef — номер версии по номеру или по имени в проекте: для инструментов MCP.
func (s *Service) VersionRef(ctx context.Context, project, ref string) (int64, error) {
	return issue.VersionRef(s.st.AdminRepo().Reads(), func(id int64) error {
		_, err := s.st.Version(ctx, id)
		return err
	}, project, ref)
}

func (s *Service) CreateFilter(ctx context.Context, in store.FilterInput) (*store.SavedFilter, error) {
	id, err := issue.CreateFilter(ctx, s.st.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.FilterByRef(ctx, strconv.FormatInt(id, 10))
}

func (s *Service) UpdateFilter(ctx context.Context, id int64, in store.FilterInput) (*store.SavedFilter, error) {
	if err := issue.UpdateFilter(ctx, s.st.AdminRepo(), id, in, ActorOf(ctx).CanAnyAuthor()); err != nil {
		return nil, err
	}
	return s.st.FilterByRef(ctx, strconv.FormatInt(id, 10))
}

func (s *Service) DeleteFilter(ctx context.Context, id int64, author string) error {
	return issue.DeleteFilter(ctx, s.st.AdminRepo(), id, author, ActorOf(ctx).CanAnyAuthor())
}

func (s *Service) CreateUser(ctx context.Context, in store.UserInput) (*store.User, error) {
	id, err := issue.CreateUser(ctx, s.st.UserRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.UserByID(ctx, id)
}

func (s *Service) UpdateUser(ctx context.Context, id int64, p store.UserPatch) (*store.User, error) {
	if err := issue.UpdateUser(ctx, s.st.UserRepo(), id, p); err != nil {
		return nil, err
	}
	return s.st.UserByID(ctx, id)
}

func (s *Service) SetPassword(ctx context.Context, username, pw string) error {
	return issue.SetPassword(ctx, s.st.UserRepo(), username, pw)
}

// SeedOwnerPassword задаёт пароль owner из окружения один раз: если пароль уже есть, не трогает.
func (s *Service) SeedOwnerPassword(ctx context.Context, pw string) (bool, error) {
	return issue.SeedOwnerPassword(ctx, s.st.UserRepo(), store.OwnerUser, pw)
}

func (s *Service) SetMember(ctx context.Context, project string, userID int64, role string) error {
	return issue.SetMember(ctx, s.st.UserRepo(), project, userID, role)
}

// Users — все пользователи; видит только администратор.
func (s *Service) Users(ctx context.Context) ([]*store.User, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Users(ctx)
}

// Members — участники проекта; видит только администратор.
func (s *Service) Members(ctx context.Context, project string) ([]*store.Member, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Members(ctx, project)
}

// Audit — журнал настроек; читает только администратор.
func (s *Service) Audit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Audit(ctx, limit)
}

// AuditPage — страница журнала настроек по id; читает только администратор.
func (s *Service) AuditPage(ctx context.Context, after int64, asc bool, limit int, total *int) ([]store.AuditEntry, bool, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, false, err
	}
	return s.st.AuditPage(ctx, after, asc, limit, total)
}
