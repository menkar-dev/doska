package service

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"

	"github.com/menkar-dev/doska/internal/issue"
)

type CommentService struct {
	demo     *DemoService
	repo     issue.EntryRepo
	units    issue.CommentUnits
	tasks    issue.TaskProjects
	projects issue.ProjectRepo
	log      issue.LogRedactor
	acl      Access
}

func NewCommentService(repo issue.EntryRepo, units issue.CommentUnits, tasks issue.TaskProjects, projects issue.ProjectRepo, log issue.LogRedactor, acl Access) *CommentService {
	return &CommentService{repo: repo, units: units, tasks: tasks, projects: projects, log: log, acl: acl}
}

func (s *Service) Comments() *CommentService { return s.comments }

func (s *CommentService) Add(ctx context.Context, task int64, author, text string) (*EntryDTO, error) {
	ctx = issue.Guarded(ctx)
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermComment); err != nil {
		return nil, err
	}
	c, err := issue.AddComment(ctx, s.units, task, author, text)
	if err != nil {
		return nil, err
	}
	return entryDTO(c.Entry()), nil
}

// Only one's own comment.
func (s *CommentService) Edit(ctx context.Context, id int64, author, text string, seen map[string]string) (*EntryDTO, error) {
	ctx = issue.Guarded(ctx)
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

// Only an administrator in the UI deletes another's comment.
func (s *CommentService) Delete(ctx context.Context, id int64, author string) error {
	ctx = issue.Guarded(ctx)
	anyAuthor, err := issue.CheckEntryWrite(ctx, s.repo, s.tasks, s.acl, id, author, true, s.acl.ViaUI(ctx))
	if err != nil {
		return err
	}
	return issue.DeleteComment(ctx, s.units, id, author, anyAuthor)
}

// Needs the UI and the administer permission.
func (s *CommentService) PurgeHistory(ctx context.Context, id int64) (int, error) {
	if !s.acl.ViaUI(ctx) {
		return 0, i18n.Forbidden("err.comment.erase_owner_only")
	}
	if err := issue.CheckEntryAdmin(ctx, s.repo, s.tasks, s.acl, id, issue.PermAdminister); err != nil {
		return 0, err
	}
	return issue.PurgeCommentHistory(ctx, s.units, id)
}

// An entry of an invisible issue answers like a missing one.
func (s *CommentService) History(ctx context.Context, id int64) (*CommentHistoryDTO, error) {
	e, revs, err := issue.CommentHistory(ctx, s.repo, s.tasks, s.acl, s.log, id)
	if err != nil {
		return nil, err
	}
	return &CommentHistoryDTO{Entry: entryDTO(e), Revisions: revisionDTOs(revs)}, nil
}

// newest first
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
