package service

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"

	"github.com/menkar-dev/doska/internal/issue"
)

// CommentService — комментарии и журнал задачи: права на задачу записи, видимость, граница транзакции, DTO наружу.
// Правила (кто правит и удаляет, история, фильтры ленты) — в issue.
type CommentService struct {
	demo     *DemoService       // nil — демо в ленте не различают
	repo     issue.EntryRepo    // чтения вне транзакции
	units    issue.CommentUnits // граница транзакции записей
	tasks    issue.TaskProjects // проект задачи: от него права
	projects issue.ProjectRepo  // существование проекта для ленты
	log      issue.LogRedactor  // скрытие событий о невидимых задачах
	acl      Access
}

func NewCommentService(repo issue.EntryRepo, units issue.CommentUnits, tasks issue.TaskProjects, projects issue.ProjectRepo, log issue.LogRedactor, acl Access) *CommentService {
	return &CommentService{repo: repo, units: units, tasks: tasks, projects: projects, log: log, acl: acl}
}

func (s *Service) Comments() *CommentService { return s.comments }

// Add пишет комментарий в задачу; упомянутых будят.
func (s *CommentService) Add(ctx context.Context, task int64, author, text string) (*EntryDTO, error) {
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermComment); err != nil {
		return nil, err
	}
	c, err := issue.AddComment(ctx, s.units, task, author, text)
	if err != nil {
		return nil, err
	}
	return entryDTO(c.Entry()), nil
}

// Edit — новый текст комментария; править можно только свой.
func (s *CommentService) Edit(ctx context.Context, id int64, author, text string, seen map[string]string) (*EntryDTO, error) {
	anyAuthor, err := issue.CheckEntryWrite(ctx, s.repo, s.tasks, s.acl, id, author, false, s.acl.ViaUI(ctx))
	if err != nil {
		return nil, err
	}
	e, err := issue.EditComment(ctx, s.units, id, author, text, seen, anyAuthor)
	if err != nil {
		return nil, err
	}
	return entryDTO(e), nil
}

// Delete помечает комментарий удалённым: чужой удаляет только администратор в интерфейсе.
func (s *CommentService) Delete(ctx context.Context, id int64, author string) error {
	anyAuthor, err := issue.CheckEntryWrite(ctx, s.repo, s.tasks, s.acl, id, author, true, s.acl.ViaUI(ctx))
	if err != nil {
		return err
	}
	return issue.DeleteComment(ctx, s.units, id, author, anyAuthor)
}

// PurgeHistory стирает прежние тексты комментария навсегда: только в интерфейсе и по праву administer проекта.
func (s *CommentService) PurgeHistory(ctx context.Context, id int64) (int, error) {
	if !s.acl.ViaUI(ctx) {
		return 0, i18n.Forbidden("err.comment.erase_owner_only")
	}
	if err := issue.CheckEntryAdmin(ctx, s.repo, s.tasks, s.acl, id, issue.PermAdminister); err != nil {
		return 0, err
	}
	return issue.PurgeCommentHistory(ctx, s.units, id)
}

// History — комментарий и его прежние тексты; запись невидимой задачи отвечает как несуществующая.
func (s *CommentService) History(ctx context.Context, id int64) (*CommentHistoryDTO, error) {
	e, revs, err := issue.CommentHistory(ctx, s.repo, s.tasks, s.acl, s.log, id)
	if err != nil {
		return nil, err
	}
	return &CommentHistoryDTO{Entry: entryDTO(e), Revisions: revisionDTOs(revs)}, nil
}

// Activity — лента журнала задач проекта (или всех видимых), свежее сверху.
func (s *CommentService) Activity(ctx context.Context, q ActivityQueryDTO) (*ActivityPageDTO, error) {
	ctx, _, err := s.demo.general(ctx, q.Project)
	if err != nil {
		return nil, err
	}
	p, err := issue.ReadActivity(ctx, s.repo, s.projects, s.acl, s.log, q.model())
	if err != nil {
		return nil, err
	}
	return &ActivityPageDTO{Items: activityDTOs(p.Items), More: p.More, LastID: p.LastID, Total: p.Total}, nil
}
