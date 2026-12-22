//go:build !prod

package store

import (
	"context"
	"io"

	"github.com/menkar-dev/doska/internal/issue"
)

// Связи, комментарии и вложения для тестов хранилища: прод идёт через service.

// LinkAdded ставит связь; added говорит, была ли она вставлена.
func (s *Store) LinkAdded(ctx context.Context, from int64, typ string, to int64, author string) (bool, error) {
	if err := s.writeIDs(ctx, from, to); err != nil {
		return false, err
	}
	return issue.Link(ctx, s.LinkUnits(), from, typ, to, author)
}

func (s *Store) Unlink(ctx context.Context, from int64, typ string, to int64, author string) error {
	if err := s.writeIDs(ctx, from, to); err != nil {
		return err
	}
	return issue.Unlink(ctx, s.LinkUnits(), from, typ, to, author)
}

// writeIDs — запись во все перечисленные задачи; первая невидимая или read-only отклоняет всё.
func (s *Store) writeIDs(ctx context.Context, ids ...int64) error {
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if err := s.canWriteTask(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Comment(ctx context.Context, id int64, author, text string) (*Entry, error) {
	if err := s.canWriteTask(ctx, id); err != nil {
		return nil, err
	}
	c, err := issue.AddComment(ctx, s.CommentUnits(), id, author, text)
	if err != nil {
		return nil, err
	}
	return c.Entry(), nil
}

func (s *Store) EditComment(ctx context.Context, id int64, author, text string, anyAuthor bool) (*Entry, error) {
	if _, err := issue.CheckEntryWrite(ctx, s.EntryRepo(), s.taskRepo(), taskRights{}, id, author, false, anyAuthor); err != nil {
		return nil, err
	}
	return issue.EditComment(ctx, s.CommentUnits(), id, author, text, nil, anyAuthor)
}

func (s *Store) DeleteComment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	if _, err := issue.CheckEntryWrite(ctx, s.EntryRepo(), s.taskRepo(), taskRights{}, id, author, true, anyAuthor); err != nil {
		return err
	}
	return issue.DeleteComment(ctx, s.CommentUnits(), id, author, anyAuthor)
}

func (s *Store) PurgeCommentHistory(ctx context.Context, id int64) (int, error) {
	if err := issue.RequireAdmin(IsAdmin(ctx)); err != nil {
		return 0, err
	}
	return issue.PurgeCommentHistory(ctx, s.CommentUnits(), id)
}

func (s *Store) Attach(ctx context.Context, task int64, name, author string, r io.Reader) (*Attachment, error) {
	if err := s.canWriteTask(ctx, task); err != nil {
		return nil, err
	}
	id, err := issue.Attach(ctx, s.AttachUnits(), s.AttachFiles(), task, name, author, r)
	if err != nil {
		return nil, err
	}
	return s.Attachment(ctx, id)
}

func (s *Store) DeleteAttachment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	if _, err := issue.CheckAttachmentDelete(ctx, s.AttachRepo(), s.taskRepo(), taskRights{}, id, author, anyAuthor); err != nil {
		return err
	}
	return issue.DeleteAttachment(ctx, s.AttachUnits(), s.AttachFiles(), id, author, anyAuthor)
}

func (s *Store) Attachment(ctx context.Context, id int64) (*Attachment, error) {
	return issue.LoadAttachment(ctx, s.AttachRepo(), s.taskRepo(), taskRights{}, id)
}

func (s *Store) Attachments(ctx context.Context, task int64) ([]*Attachment, error) {
	return issue.TaskAttachmentList(ctx, s.AttachRepo(), s.taskRepo(), taskRights{}, task)
}

// CommentEntry — запись журнала с числом ревизий: для проверки видимости комментария.
func (s *Store) CommentEntry(ctx context.Context, id int64) (*Entry, error) {
	if err := s.seeVia(ctx, "entries", id); err != nil {
		return nil, err
	}
	return issue.EntryWithRevisions(ctx, s.EntryRepo(), id)
}

// CommentHistory — комментарий и его прежние тексты, старые первыми.
func (s *Store) CommentHistory(ctx context.Context, id int64) (*Entry, []Revision, error) {
	return issue.CommentHistory(ctx, s.EntryRepo(), s.taskRepo(), taskRights{}, s, id)
}

// feedRights — права читающего ленту: принципал из контекста.
type feedRights struct{ taskRights }

func (feedRights) SeesAll(ctx context.Context) bool { return issue.SeesAll(ctx) }

// Activity — лента журнала задач проекта (или всех), свежее сверху.
func (s *Store) Activity(ctx context.Context, f ActivityFilter) ([]*Activity, bool, error) {
	p, err := issue.ReadActivity(ctx, s.EntryRepo(), s.ProjectRepo(), feedRights{}, s, f)
	if err != nil {
		return nil, false, err
	}
	return p.Items, p.More, nil
}
