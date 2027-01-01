package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

type WorklogService struct {
	repo  issue.WorklogRepo
	units issue.WorklogUnits
	tasks issue.TaskProjects
	acl   Access
	today func() string // the default day of a worklog and the limit on future days
}

func NewWorklogService(repo issue.WorklogRepo, units issue.WorklogUnits, tasks issue.TaskProjects, acl Access, today func() string) *WorklogService {
	return &WorklogService{repo: repo, units: units, tasks: tasks, acl: acl, today: today}
}

func (s *Service) Worklogs() *WorklogService { return s.worklogs }

// An entry of an invisible issue answers like a missing issue.
func (s *WorklogService) Get(ctx context.Context, id int64) (*WorklogDTO, error) {
	w, err := issue.LoadWorklog(ctx, s.repo, s.tasks, s.acl, id)
	if err != nil {
		return nil, err
	}
	return worklogDTO(w), nil
}

// newest first
func (s *WorklogService) List(ctx context.Context, task int64) ([]*WorklogDTO, error) {
	ws, err := issue.TaskWorklogs(ctx, s.repo, s.tasks, s.acl, task)
	if err != nil {
		return nil, err
	}
	return worklogDTOs(ws), nil
}

func (s *WorklogService) Log(ctx context.Context, task int64, in LogWorkInputDTO) (*WorklogDTO, error) {
	ctx = issue.Guarded(ctx)
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermEdit); err != nil {
		return nil, err
	}
	wid, err := issue.LogWork(ctx, s.units, task, in.model(), s.today())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, wid)
}

// Only an administrator in the UI deletes another's.
func (s *WorklogService) Delete(ctx context.Context, id int64, author string) error {
	ctx = issue.Guarded(ctx)
	anyAuthor, err := issue.CheckWorklogDelete(ctx, s.repo, s.tasks, s.acl, id, author, s.acl.ViaUI(ctx))
	if err != nil {
		return err
	}
	return issue.DeleteWorklog(ctx, s.units, id, author, anyAuthor)
}
