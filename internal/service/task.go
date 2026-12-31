package service

import (
	"context"
	"slices"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// пока их домены не перенесены из хранилища
type TaskExtras interface {
	Extras(ctx context.Context, id int64) (*store.TaskExtras, error)
}

// Видимость и права записи — через Access; в SQL списка видимость — предикат из принципала.
type TaskService struct {
	// the addresses of a pull request, built by the connector of its server
	pullURL func(server, path string, number int) (string, string)
	repo    issue.TaskRepo
	wf      issue.WorkflowReader
	works   issue.WorklogRepo
	extras  TaskExtras
	past    issue.SprintPast
	git     issue.GitReads
	now     func() time.Time
	acl     Access
	writes  issue.Repo
	fields  *FieldService
}

func NewTaskService(repo issue.TaskRepo, units issue.TaskUnits, wf issue.WorkflowReader, works issue.WorklogRepo, extras TaskExtras, past issue.SprintPast, git issue.GitReads, acl Access) *TaskService {
	s := &TaskService{now: time.Now, git: git, repo: repo, wf: wf, works: works, extras: extras, past: past, acl: acl}
	s.writes = issue.NewRepo(units, issue.TaskAccess{Tasks: repo, Rights: acl, Resolve: s.Resolve})
	return s
}

func (s *TaskService) Planning(reads issue.PlanReads) issue.PlanRepo {
	return struct {
		issue.Repo
		issue.PlanReads
	}{s.writes, reads}
}

func (s *TaskService) canSee(ctx context.Context) func(string) bool {
	return func(p string) bool { return s.acl.CanSee(ctx, p) }
}

// невидимая отвечает как несуществующая
func (s *TaskService) Get(ctx context.Context, id int64) (*issue.Task, error) {
	return issue.LoadTask(ctx, s.repo, id, s.canSee(ctx))
}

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
	git, err := issue.LoadTaskGit(ctx, s.git, id, t.Project, s.now())
	if err != nil {
		return nil, err
	}
	for _, w := range git {
		for _, p := range w.Pulls {
			if s.pullURL != nil {
				p.URL, p.ChecksURL = s.pullURL(p.Server, p.Path, p.Number)
			}
		}
	}
	var screen []string
	var fields issue.Screen
	if s.fields != nil {
		if screen, fields, err = s.fields.screenOf(ctx, t.Project, t.Type); err != nil {
			return nil, err
		}
	}
	return &store.TaskDetail{Screen: screen, Resolved: fields, Git: git, Task: *t, Sprints: issue.SprintPath(past, t), Relations: issue.GroupLinks(links, s.canSee(ctx)), Log: x.Log,
		Allowed: issue.AllowedFrom(w, t), Worklog: ws, Attachments: x.Attachments, Watchers: x.Watchers}, nil
}

func (s *TaskService) List(ctx context.Context, f store.Filter) ([]*issue.Task, error) {
	return s.repo.List(ctx, f)
}

// CardCounts reads the comments and files of a whole board at once.
func (s *TaskService) CardCounts(ctx context.Context, project string) (map[int64]issue.CardCount, error) {
	return s.repo.CardCounts(ctx, project)
}

// HasOwnIssue: is there an issue on which @assignee gives the caller anything.
func (s *TaskService) HasOwnIssue(ctx context.Context) (bool, error) {
	p := PrincipalOf(ctx)
	if p == nil || !p.Rights.OwnAnywhere() {
		return false, nil
	}
	ts, err := s.repo.List(ctx, store.Filter{Assignee: p.Name})
	return slices.ContainsFunc(ts, func(t *issue.Task) bool {
		return slices.ContainsFunc(issue.OwnPermissions, func(perm string) bool { return p.CanOn(perm, t.Project, t.AssigneeID, t.AuthorID) })
	}), err
}

func (s *TaskService) Summary(ctx context.Context, archivedProjects bool) (*issue.Summary, error) {
	ts, err := s.repo.List(ctx, store.Filter{ArchivedProject: archivedProjects})
	if err != nil {
		return nil, err
	}
	return issue.Summarize(ts, archivedProjects), nil
}

func (s *TaskService) Assignees(ctx context.Context) ([]string, error) { return s.repo.Assignees(ctx) }

// в том числе по прежнему ключу
func (s *TaskService) Resolve(ctx context.Context, ref string) (int64, error) {
	return issue.ResolveVisible(ctx, s.repo, ref, s.canSee(ctx))
}

// nil и пустая строка — 0
func (s *TaskService) ResolveAny(ctx context.Context, v any) (int64, error) {
	return issue.ResolveAny(v, func(ref string) (int64, error) { return s.Resolve(ctx, ref) })
}

// id нужен и тогда, когда перечитать задачу не вышло
type Created struct {
	ID      int64
	Task    *issue.Task
	ReadErr error
}

func (c *Created) Full() (*issue.Task, error) { return c.Task, c.ReadErr }

type Updated struct {
	Before, After *issue.Task
	ReadErr       error
}

func (u *Updated) Full() (*issue.Task, error) { return u.After, u.ReadErr }

// связи — той же транзакцией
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

// С withBefore ошибка перечитывания после записи — не ошибка запроса (After == nil).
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
	return &Updated{Before: before, After: after, ReadErr: readErr}, nil
}

func (s *TaskService) BulkEdit(ctx context.Context, in TaskBulkDTO) (*store.BulkResult, error) {
	return s.bulk(ctx, in.model())
}

func (s *TaskService) UndoMove(ctx context.Context, in UndoMoveDTO) (*store.BulkResult, error) {
	out, err := issue.UndoMove(ctx, s.writes, issue.UndoInput{IDs: in.IDs, IfUpdatedAt: in.IfUpdatedAt, Author: in.Author})
	if err != nil {
		return nil, err
	}
	return s.Batched(ctx, in.IDs, false, out)
}

// для разбора команд, у которого своя форма входа
func (s *TaskService) bulk(ctx context.Context, in issue.BulkInput) (*store.BulkResult, error) {
	out, err := issue.Bulk(ctx, s.writes, in)
	if err != nil {
		return nil, err
	}
	return s.Batched(ctx, in.IDs, in.DryRun, out)
}

// после пробного прогона — из его транзакции, иначе перечитываются
func (s *TaskService) Batched(ctx context.Context, ids []int64, dry bool, out *issue.BatchOut) (*store.BulkResult, error) {
	tasks, err := issue.BatchedTasks(ctx, s.repo, ids, dry, out)
	if err != nil {
		return nil, err
	}
	return &store.BulkResult{DryRun: dry, Sprints: out.Sprints, Warnings: out.Warnings, Tasks: tasks, Count: len(tasks)}, nil
}

func (s *TaskService) Move(ctx context.Context, id, before, after int64, then []int64, author string) (*issue.Task, error) {
	if err := issue.MoveInBacklog(ctx, s.writes, id, before, after, then, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}
