package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// WorklogService — сценарии учёта времени над портами: права по проекту задачи, граница транзакции, DTO наружу.
type WorklogService struct {
	repo  issue.WorklogRepo  // чтения вне транзакции
	units issue.WorklogUnits // граница транзакции записей
	tasks issue.TaskProjects // проект задачи: от него права
	acl   Access
	today func() string // «сегодня» хранилища: день списания по умолчанию и граница будущего
}

func NewWorklogService(repo issue.WorklogRepo, units issue.WorklogUnits, tasks issue.TaskProjects, acl Access, today func() string) *WorklogService {
	return &WorklogService{repo: repo, units: units, tasks: tasks, acl: acl, today: today}
}

func (s *Service) Worklogs() *WorklogService { return s.worklogs }

// Get — запись журнала работ; запись невидимой задачи отвечает как несуществующая задача.
func (s *WorklogService) Get(ctx context.Context, id int64) (*WorklogDTO, error) {
	w, err := issue.LoadWorklog(ctx, s.repo, s.tasks, s.acl, id)
	if err != nil {
		return nil, err
	}
	return worklogDTO(w), nil
}

// List — журнал работ видимой задачи, свежие сверху.
func (s *WorklogService) List(ctx context.Context, task int64) ([]*WorklogDTO, error) {
	ws, err := issue.TaskWorklogs(ctx, s.repo, s.tasks, s.acl, task)
	if err != nil {
		return nil, err
	}
	return worklogDTOs(ws), nil
}

// Log списывает время на задачу; наружу — перечитанная запись.
func (s *WorklogService) Log(ctx context.Context, task int64, in LogWorkInputDTO) (*WorklogDTO, error) {
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermEdit); err != nil {
		return nil, err
	}
	wid, err := issue.LogWork(ctx, s.units, task, in.model(), s.today())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, wid)
}

// Delete стирает запись и возвращает её время в остаток: чужую — только администратор в интерфейсе.
func (s *WorklogService) Delete(ctx context.Context, id int64, author string) error {
	anyAuthor, err := issue.CheckWorklogDelete(ctx, s.repo, s.tasks, s.acl, id, author, s.acl.ViaUI(ctx))
	if err != nil {
		return err
	}
	return issue.DeleteWorklog(ctx, s.units, id, author, anyAuthor)
}
