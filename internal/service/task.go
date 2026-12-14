package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// TaskExtras — то, что лежит в карточке сверх задачи и связей: журнал, вложения, наблюдатели.
// Их домены в хранилище, пока не перенесены.
type TaskExtras interface {
	Extras(ctx context.Context, id int64) (*store.TaskExtras, error)
}

// TaskService — чтения задач: карточка, список, итоги, ссылки. Видимость проекта — через Access; в SQL списка
// она предикат из принципала.
type TaskService struct {
	repo   issue.TaskRepo
	wf     issue.WorkflowReader
	works  issue.WorklogRepo
	extras TaskExtras
	acl    Access
}

func NewTaskService(repo issue.TaskRepo, wf issue.WorkflowReader, works issue.WorklogRepo, extras TaskExtras, acl Access) *TaskService {
	return &TaskService{repo: repo, wf: wf, works: works, extras: extras, acl: acl}
}

func (s *TaskService) canSee(ctx context.Context) func(string) bool {
	return func(p string) bool { return s.acl.CanSee(ctx, p) }
}

// Get — задача; невидимая отвечает как несуществующая.
func (s *TaskService) Get(ctx context.Context, id int64) (*issue.Task, error) {
	return issue.LoadTask(ctx, s.repo, id, s.canSee(ctx))
}

// Detail — карточка: задача, переходы из статуса, связи, журнал.
func (s *TaskService) Detail(ctx context.Context, id int64) (*store.TaskDetail, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	w, err := issue.LoadWorkflow(ctx, s.wf, t.WorkflowID)
	if err != nil {
		return nil, err
	}
	links, err := s.repo.Links(ctx, id)
	if err != nil {
		return nil, err
	}
	ws, err := s.works.TaskWorklogs(ctx, id)
	if err != nil {
		return nil, err
	}
	x, err := s.extras.Extras(ctx, id)
	if err != nil {
		return nil, err
	}
	return &store.TaskDetail{Task: *t, Relations: issue.GroupLinks(links, s.canSee(ctx)), Log: x.Log,
		Allowed: issue.AllowedFrom(w, t), Worklog: ws, Attachments: x.Attachments, Watchers: x.Watchers}, nil
}

// List — задачи по фильтру; проекты, которых читающий не видит, отсекает SQL.
func (s *TaskService) List(ctx context.Context, f store.Filter) ([]*issue.Task, error) {
	return s.repo.List(ctx, f)
}

// Summary — итоги для шапки бэклога.
func (s *TaskService) Summary(ctx context.Context, archivedProjects bool) (*issue.Summary, error) {
	ts, err := s.repo.List(ctx, store.Filter{ArchivedProject: archivedProjects})
	if err != nil {
		return nil, err
	}
	return issue.Summarize(ts, archivedProjects), nil
}

// Assignees — исполнители видимых задач.
func (s *TaskService) Assignees(ctx context.Context) ([]string, error) { return s.repo.Assignees(ctx) }

// Resolve — номер задачи по «12», «#12» или ключу «TSK-12» (в том числе прежнему).
func (s *TaskService) Resolve(ctx context.Context, ref string) (int64, error) {
	return issue.ResolveVisible(ctx, s.repo, ref, s.canSee(ctx))
}

// ResolveAny — то же для значения JSON: число или строка; nil и пустая строка — 0.
func (s *TaskService) ResolveAny(ctx context.Context, v any) (int64, error) {
	return issue.ResolveAny(v, func(ref string) (int64, error) { return s.Resolve(ctx, ref) })
}

func (s *Service) Tasks() *TaskService { return s.tasks }
