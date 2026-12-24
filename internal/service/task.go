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

// TaskService — задачи: чтения (карточка, список, итоги, ссылки) и записи (создание, правка, переходы, пакет, ранг).
// Видимость и права записи — через Access; в SQL списка видимость — предикат из принципала. Транзакция записи — единица
// работы units: сценарии issue берут у неё репозитории доменов.
type TaskService struct {
	repo   issue.TaskRepo
	wf     issue.WorkflowReader
	works  issue.WorklogRepo
	extras TaskExtras
	past   issue.SprintPast
	acl    Access
	writes issue.Repo // единицы работы и права на запись
}

func NewTaskService(repo issue.TaskRepo, units issue.TaskUnits, wf issue.WorkflowReader, works issue.WorklogRepo, extras TaskExtras, past issue.SprintPast, acl Access) *TaskService {
	s := &TaskService{repo: repo, wf: wf, works: works, extras: extras, past: past, acl: acl}
	s.writes = issue.NewRepo(units, issue.TaskAccess{Tasks: repo, Rights: acl, Resolve: s.Resolve})
	return s
}

// Planning — порт планирования спринта: пакет правок задач с правами записи плюс чтения вне единицы работы.
func (s *TaskService) Planning(reads issue.PlanReads) issue.PlanRepo {
	return struct {
		issue.Repo
		issue.PlanReads
	}{s.writes, reads}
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
	past, err := s.past.PastSprints(ctx, id)
	if err != nil {
		return nil, err
	}
	return &store.TaskDetail{Task: *t, Sprints: issue.SprintPath(past, t), Relations: issue.GroupLinks(links, s.canSee(ctx)), Log: x.Log,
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

// Created — итог создания: id нужен и тогда, когда перечитать задачу после записи не вышло.
type Created struct {
	ID      int64
	Task    *issue.Task
	ReadErr error
}

func (c *Created) Full() (*issue.Task, error) { return c.Task, c.ReadErr }

// Updated — итог правки; Before заполнен, только если его просили.
type Updated struct {
	Before, After *issue.Task
	ReadErr       error
}

func (u *Updated) Full() (*issue.Task, error) { return u.After, u.ReadErr }

// Create создаёт задачу вместе со связями одной транзакцией и перечитывает её.
func (s *TaskService) Create(ctx context.Context, in TaskCreateDTO) (*Created, error) {
	id, warned, err := issue.Create(ctx, s.writes, in.model())
	if err != nil {
		return nil, err
	}
	t, readErr := s.Get(ctx, id)
	if readErr != nil {
		return &Created{ID: id, ReadErr: readErr}, nil
	}
	t.Warnings = warned
	return &Created{ID: id, Task: t}, nil
}

// Update правит задачу (в том числе переводит по процессу); withBefore читает её «до» в той же транзакции, и тогда
// ошибка перечитывания после записи не ошибка запроса (After == nil).
func (s *TaskService) Update(ctx context.Context, id int64, p TaskPatchDTO, withBefore bool) (*Updated, error) {
	var before *issue.Task
	var snap func(issue.Tx) error
	if withBefore {
		snap = func(tx issue.Tx) error {
			b, err := tx.Snapshot(ctx, id)
			before = b
			return err
		}
	}
	warned, err := issue.Update(ctx, s.writes, id, p.model(), snap)
	if err != nil {
		return nil, err
	}
	after, readErr := s.Get(ctx, id)
	if readErr == nil {
		after.Warnings = warned
	} else {
		after = nil
	}
	if withBefore {
		readErr = nil
	}
	return &Updated{Before: before, After: after, ReadErr: readErr}, nil
}

// BulkEdit — массовая правка полей: всё или ничего.
func (s *TaskService) BulkEdit(ctx context.Context, in TaskBulkDTO) (*store.BulkResult, error) {
	return s.bulk(ctx, in.model())
}

// bulk — тот же пакет по модели: так его зовёт разбор команд, у которого своя форма входа.
func (s *TaskService) bulk(ctx context.Context, in issue.BulkInput) (*store.BulkResult, error) {
	out, err := issue.Bulk(ctx, s.writes, in)
	if err != nil {
		return nil, err
	}
	return s.Batched(ctx, in.IDs, in.DryRun, out)
}

// Batched собирает итог пакета: задачи «после» пробного прогона пришли из его транзакции, иначе перечитываются.
func (s *TaskService) Batched(ctx context.Context, ids []int64, dry bool, out *issue.BatchOut) (*store.BulkResult, error) {
	tasks, err := issue.BatchedTasks(ctx, s.repo, ids, dry, out)
	if err != nil {
		return nil, err
	}
	return &store.BulkResult{DryRun: dry, Sprints: out.Sprints, Warnings: out.Warnings, Tasks: tasks, Count: len(tasks)}, nil
}

// Move ставит задачу бэклога перед before или после after (ровно одно из двух) и возвращает её.
func (s *TaskService) Move(ctx context.Context, id, before, after int64, author string) (*issue.Task, error) {
	if err := issue.MoveInBacklog(ctx, s.writes, id, before, after, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}
