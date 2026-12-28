package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

type EntryRepo interface {
	Entry(ctx context.Context, id int64) (e *Entry, found bool, err error)
	RevisionCount(ctx context.Context, id int64) (int, error)
	Revisions(ctx context.Context, id int64) ([]Revision, error)
	TaskEntries(ctx context.Context, task int64) ([]Entry, error)
	// total -1, если q.Total не просили.
	Feed(ctx context.Context, q FeedQuery) (items []*Activity, total int, err error)
}

// Пишет только журнал и ревизии.
type EntryTx interface {
	EntryRepo
	AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error)
	AppendComment(ctx context.Context, task int64, author, text string) (int64, error)
	AddRevision(ctx context.Context, entry int64, text, author, at, action string) error
	SetText(ctx context.Context, entry int64, text, at string) error
	MarkDeleted(ctx context.Context, entry int64, by, at string) error
	// Только ещё не стёртые.
	PurgeRevisions(ctx context.Context, entry int64, at string) (int64, error)
}

type CommentTaskOps interface {
	TouchAt(ctx context.Context, task int64, at string) (found bool, err error)
}

type CommentUnit interface {
	Sink
	CommentTaskOps
	Stamp() string
	EntryTx() EntryTx
	DropNotifications(ctx context.Context, entry int64) error
}

type CommentUnits interface {
	Write(ctx context.Context, fn func(CommentUnit) error) error
}

type LogRedactor interface {
	// При ошибке записей нет вовсе.
	RedactLog(ctx context.Context, entries []Entry) ([]Entry, error)
}

type ActivityRights interface {
	ProjectRights
	SeesAll(ctx context.Context) bool
}
