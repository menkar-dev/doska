package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func (s *Service) CreateProject(ctx context.Context, in store.ProjectInput) (*store.Project, error) {
	return s.st.CreateProject(ctx, in)
}

func (s *Service) UpdateProject(ctx context.Context, key string, in store.ProjectInput) (*store.Project, error) {
	return s.st.UpdateProject(ctx, key, in)
}

func (s *Service) ArchiveProject(ctx context.Context, key string, confirm bool, author string) (*store.Project, error) {
	return s.st.ArchiveProject(ctx, key, confirm, author)
}

func (s *Service) UnarchiveProject(ctx context.Context, key, author string) (*store.Project, error) {
	return s.st.UnarchiveProject(ctx, key, author)
}

func (s *Service) DeleteProject(ctx context.Context, key string, confirmTasks int, author string) error {
	return s.st.DeleteProject(ctx, key, confirmTasks, author)
}

func (s *Service) CreateWorkflow(ctx context.Context, in store.WorkflowInput) (*workflow.Workflow, error) {
	return s.st.CreateWorkflow(ctx, in)
}

func (s *Service) SaveWorkflow(ctx context.Context, id int64, in store.WorkflowInput) (*store.Plan, error) {
	return s.st.SaveWorkflow(ctx, id, in)
}

func (s *Service) DeleteWorkflow(ctx context.Context, id int64, author string) error {
	return s.st.DeleteWorkflow(ctx, id, author)
}

func (s *Service) SetProjectWorkflow(ctx context.Context, key string, in store.ProjectWorkflowInput) (*store.Plan, error) {
	return s.st.SetProjectWorkflow(ctx, key, in)
}

func (s *Service) CreateLabel(ctx context.Context, in store.LabelInput) (*store.Label, error) {
	return s.st.CreateLabel(ctx, in)
}

func (s *Service) UpdateLabel(ctx context.Context, key string, in store.LabelInput) (*store.Label, error) {
	return s.st.UpdateLabel(ctx, key, in)
}

func (s *Service) MergeLabel(ctx context.Context, from, into, author string) (*store.Label, error) {
	return s.st.MergeLabel(ctx, from, into, author)
}

func (s *Service) DeleteLabel(ctx context.Context, key string, confirm int, author string) (skipped int, err error) {
	return s.st.DeleteLabel(ctx, key, confirm, author)
}

func (s *Service) SetChecklists(ctx context.Context, project string, in map[string]store.ChecklistCfg, author string) (map[string]store.ChecklistView, error) {
	return s.st.SetChecklists(ctx, project, in, author)
}

func (s *Service) SetBoardSettings(ctx context.Context, project string, c store.BoardCfg, author string) (store.BoardCfg, error) {
	return s.st.SetBoardSettings(ctx, project, c, author)
}

func (s *Service) CreateUser(ctx context.Context, in store.UserInput) (*store.User, error) {
	return s.st.CreateUser(ctx, in)
}

func (s *Service) UpdateUser(ctx context.Context, id int64, p store.UserPatch) (*store.User, error) {
	return s.st.UpdateUser(ctx, id, p)
}

func (s *Service) SetPassword(ctx context.Context, username, pw string) error {
	return s.st.SetPassword(ctx, username, pw)
}

func (s *Service) SetMember(ctx context.Context, project string, userID int64, role string) error {
	return s.st.SetMember(ctx, project, userID, role)
}
