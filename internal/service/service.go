// Package service — вход адаптеров (web, mcp, view): запись и чтения доски. Наружу уходит DTO,
// внутри — модель от репозиториев store и правила internal/issue (docs/service-layer.md).
package service

import (
	"context"
	"io"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

// Service — единственная точка записи для REST, UI и MCP.
type Service struct {
	st        *store.Store
	workflows *WorkflowService
	versions  *VersionService
	filters   *FilterService
	labels    *LabelService
	projects  *ProjectService
	sprints   *SprintService
	users     *UserService
	auth      *AuthService
	audit     *AuditService
	tasks     *TaskService
	worklogs  *WorklogService
	reports   *ReportService
	suggest   *jql.Suggester
}

// New — точка сборки доменных сервисов над портами хранилища.
func New(st *store.Store) *Service {
	acl := principalAccess{}
	hasher := st.Hasher()
	tasks := NewTaskService(st.TaskRepo(), st.WorkflowRepo(), st.WorklogRepo(), st, acl)
	versions := NewVersionService(st.VersionRepo(), st.AdminRepo(), st.AdminRepo().Reads(), st, acl, st.Today)
	sprints := NewSprintService(st.SprintRepo(), st.SprintUnits(), st.Planning(), st, acl, st.Today)
	projects := NewProjectService(st.ProjectRepo(), st.AdminRepo(), acl)
	return &Service{st: st,
		workflows: NewWorkflowService(st.WorkflowRepo(), st.AdminRepo(), acl),
		versions:  versions,
		filters:   NewFilterService(st.FilterRepo(), st.AdminRepo(), acl, st),
		labels:    NewLabelService(st.LabelRepo(), st.AdminRepo(), acl),
		projects:  projects,
		sprints:   sprints,
		users:     NewUserService(st.UserRepo(), st.UserUnits(), hasher, st.ProjectRepo(), acl),
		auth:      NewAuthService(st.UserRepo(), st.SessionRepo(), st.UserUnits(), hasher),
		audit:     NewAuditService(st.AuditRepo(), acl),
		tasks:     tasks,
		worklogs:  NewWorklogService(st.WorklogRepo(), st.WorklogUnits(), st.TaskRepo(), acl, st.Today),
		suggest:   jql.NewSuggester(st.SuggestRepo(), tasks),
		reports:   NewReportService(st.ReportRepo(), tasks, sprints, projects, versions, func() time.Time { return st.Now() }),
	}
}

func (s *Service) Resolve(ctx context.Context, ref string) (int64, error) {
	return s.tasks.Resolve(ctx, ref)
}

func (s *Service) Ref(ctx context.Context, v any) (int64, error) { return s.tasks.ResolveAny(ctx, v) }

// RefRequired — как Ref, но пустая ссылка отказ empty: текст отказа у каждого канала свой.
func (s *Service) RefRequired(ctx context.Context, v any, empty func() error) (int64, error) {
	id, err := s.tasks.ResolveAny(ctx, v)
	if err == nil && id == 0 {
		err = empty()
	}
	return id, err
}

// Created — итог создания: id нужен и тогда, когда перечитать задачу после записи не вышло.
type Created struct {
	ID      int64
	Task    *store.Task
	ReadErr error
}

func (c *Created) Full() (*store.Task, error) { return c.Task, c.ReadErr }

// Updated — итог правки; Before заполнен, только если его просили.
type Updated struct {
	Before, After *store.Task
	ReadErr       error
}

func (u *Updated) Full() (*store.Task, error) { return u.After, u.ReadErr }

func (s *Service) Create(ctx context.Context, n issue.NewTask) (*Created, error) {
	id, warned, err := issue.Create(ctx, s.st.Issues(), n)
	if err != nil {
		return nil, err
	}
	t, readErr := s.st.Get(ctx, id)
	if readErr != nil {
		return &Created{ID: id, ReadErr: readErr}, nil
	}
	t.Warnings = warned
	return &Created{ID: id, Task: t}, nil
}

// Update правит задачу; withBefore читает её «до» в той же транзакции, и тогда ошибка
// перечитывания после записи не ошибка запроса (After == nil).
func (s *Service) Update(ctx context.Context, id int64, p store.Patch, withBefore bool) (*Updated, error) {
	var before *store.Task
	var snap func(issue.Tx) error
	if withBefore {
		snap = func(tx issue.Tx) error {
			b, err := tx.Snapshot(ctx, id)
			if err == nil {
				before = b.(*store.Task)
			}
			return err
		}
	}
	warned, err := issue.Update(ctx, s.st.Issues(), id, p, snap)
	if err != nil {
		return nil, err
	}
	after, readErr := s.st.Get(ctx, id)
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

func (s *Service) BulkEdit(ctx context.Context, in store.BulkInput) (*store.BulkResult, error) {
	out, err := issue.Bulk(ctx, s.st.Issues(), in)
	if err != nil {
		return nil, err
	}
	return s.st.Batched(ctx, in.IDs, in.DryRun, out)
}

func (s *Service) Comment(ctx context.Context, id int64, author, text string) (*store.Entry, error) {
	c, err := issue.AddComment(ctx, s.st.CommentRepo(), id, author, text)
	if err != nil {
		return nil, err
	}
	return store.NewEntry(c), nil
}

func (s *Service) Link(ctx context.Context, from int64, typ string, to int64, author string) (added bool, err error) {
	return issue.Link(ctx, s.st.LinkRepo(), from, typ, to, author)
}

func (s *Service) Unlink(ctx context.Context, from int64, typ string, to int64, author string) error {
	return issue.Unlink(ctx, s.st.LinkRepo(), from, typ, to, author)
}

func (s *Service) Move(ctx context.Context, id, before, after int64, author string) (*store.Task, error) {
	if err := issue.MoveInBacklog(ctx, s.st.Issues(), id, before, after, author); err != nil {
		return nil, err
	}
	return s.st.Get(ctx, id)
}

func (s *Service) EditComment(ctx context.Context, id int64, author, text string) (*store.Entry, error) {
	e, err := issue.EditComment(ctx, s.st.CommentRepo(), id, author, text, ActorOf(ctx).CanAnyAuthor())
	if err != nil {
		return nil, err
	}
	return e.(*store.Entry), nil
}

func (s *Service) DeleteComment(ctx context.Context, id int64, author string) error {
	return issue.DeleteComment(ctx, s.st.CommentRepo(), id, author, ActorOf(ctx).CanAnyAuthor())
}

func (s *Service) PurgeCommentHistory(ctx context.Context, id int64) (int, error) {
	return issue.PurgeCommentHistory(ctx, s.st.CommentRepo(), id)
}

func (s *Service) Attach(ctx context.Context, taskID int64, name, author string, r io.Reader) (*store.Attachment, error) {
	id, err := issue.Attach(ctx, s.st.AttachRepo(), taskID, name, author, r)
	if err != nil {
		return nil, err
	}
	return s.st.Attachment(ctx, id)
}

func (s *Service) DeleteAttachment(ctx context.Context, id int64, author string) error {
	return issue.DeleteAttachment(ctx, s.st.AttachRepo(), id, author, ActorOf(ctx).CanAnyAuthor())
}

func (s *Service) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	return issue.MarkRead(ctx, s.st.NotifyRepo(), who, ids, all)
}

func (s *Service) Watch(ctx context.Context, taskID int64, who string, on bool) ([]store.Watcher, error) {
	return issue.Watch(ctx, s.st.NotifyRepo(), taskID, who, on)
}
