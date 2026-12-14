//go:build !prod

package store

import (
	"context"
	"io"

	"github.com/menkar-dev/doska/internal/issue"
)

// Связи, комментарии, учёт времени и вложения для тестов хранилища: прод идёт через service.

// LinkAdded ставит связь; added говорит, была ли она вставлена.
func (s *Store) LinkAdded(ctx context.Context, from int64, typ string, to int64, author string) (bool, error) {
	return issue.Link(ctx, s.LinkRepo(), from, typ, to, author)
}

func (s *Store) Unlink(ctx context.Context, from int64, typ string, to int64, author string) error {
	return issue.Unlink(ctx, s.LinkRepo(), from, typ, to, author)
}

func (s *Store) Comment(ctx context.Context, id int64, author, text string) (*Entry, error) {
	c, err := issue.AddComment(ctx, s.CommentRepo(), id, author, text)
	if err != nil {
		return nil, err
	}
	return NewEntry(c), nil
}

func (s *Store) EditComment(ctx context.Context, id int64, author, text string, anyAuthor bool) (*Entry, error) {
	e, err := issue.EditComment(ctx, s.CommentRepo(), id, author, text, anyAuthor)
	if err != nil {
		return nil, err
	}
	return e.(*Entry), nil
}

func (s *Store) DeleteComment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return issue.DeleteComment(ctx, s.CommentRepo(), id, author, anyAuthor)
}

func (s *Store) PurgeCommentHistory(ctx context.Context, id int64) (int, error) {
	return issue.PurgeCommentHistory(ctx, s.CommentRepo(), id)
}

func (s *Store) LogWork(ctx context.Context, id int64, in LogWorkInput) (*Worklog, error) {
	wid, err := issue.LogWork(ctx, s.WorkRepo(), id, in)
	if err != nil {
		return nil, err
	}
	return s.Worklog(ctx, wid)
}

func (s *Store) DeleteWorklog(ctx context.Context, wid int64, author string, anyAuthor bool) error {
	return issue.DeleteWorklog(ctx, s.WorkRepo(), wid, author, anyAuthor)
}

func (s *Store) Attach(ctx context.Context, task int64, name, author string, r io.Reader) (*Attachment, error) {
	id, err := issue.Attach(ctx, s.AttachRepo(), task, name, author, r)
	if err != nil {
		return nil, err
	}
	return s.Attachment(ctx, id)
}

func (s *Store) DeleteAttachment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return issue.DeleteAttachment(ctx, s.AttachRepo(), id, author, anyAuthor)
}

// CommentEntry — запись журнала с числом ревизий: для проверки видимости комментария.
func (s *Store) CommentEntry(ctx context.Context, id int64) (*Entry, error) {
	if err := s.seeVia(ctx, "entries", id); err != nil {
		return nil, err
	}
	e, _, err := loadComment(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	e.Revisions, err = s.revisionCount(ctx, id)
	return e, err
}
