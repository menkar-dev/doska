package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// EntryRepo — порт хранения журнала задач и комментариев: чтения, без правил. Видимость и права проверяет сервис.
type EntryRepo interface {
	// Entry — запись по номеру (без числа ревизий); found == false — такой нет.
	Entry(ctx context.Context, id int64) (e *Entry, found bool, err error)
	RevisionCount(ctx context.Context, id int64) (int, error)
	// Revisions — прежние тексты комментария, старые первыми.
	Revisions(ctx context.Context, id int64) ([]Revision, error)
	// TaskEntries — журнал задачи по возрастанию id, события на языке читателя; у правленых и удалённых — история.
	TaskEntries(ctx context.Context, task int64) ([]Entry, error)
	// Feed — записи ленты вместе с задачей, не больше q.Limit; total — сколько записей подходит фильтру без курсора
	// (-1, если q.Total не просили).
	Feed(ctx context.Context, q FeedQuery) (items []*Activity, total int, err error)
}

// EntryTx — репозиторий над единицей работы: чтения видят её записи; пишет только журнал и ревизии.
type EntryTx interface {
	EntryRepo
	// AppendEvent и AppendComment — запись журнала: их зовут обработчики эффектов в транзакции любого домена.
	AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error)
	AppendComment(ctx context.Context, task int64, author, text string) (int64, error)
	AddRevision(ctx context.Context, entry int64, text, author, at, action string) error
	SetText(ctx context.Context, entry int64, text, at string) error
	MarkDeleted(ctx context.Context, entry int64, by, at string) error
	// PurgeRevisions стирает тексты ещё не стёртых ревизий и возвращает их число.
	PurgeRevisions(ctx context.Context, entry int64, at string) (int64, error)
}

// CommentTaskOps — запись домена задач, которая нужна комментариям; уйдёт вместе с ним.
type CommentTaskOps interface {
	// TouchAt сдвигает updated_at задачи; found == false — задачи нет.
	TouchAt(ctx context.Context, task int64, at string) (found bool, err error)
}

// CommentUnit — единица работы комментариев: репозиторий журнала, запись задачи, уведомления и события.
type CommentUnit interface {
	// Sink — запись комментария, события о стирании истории и упоминания.
	Sink
	CommentTaskOps
	Stamp() string
	EntryTx() EntryTx
	// DropNotifications удаляет уведомления об удалённой записи (домен уведомлений).
	DropNotifications(ctx context.Context, entry int64) error
}

// CommentUnits — граница транзакции сценариев комментариев.
type CommentUnits interface {
	Write(ctx context.Context, fn func(CommentUnit) error) error
}

// LogRedactor убирает из журнала события, в которых названа невидимая читающему задача или проект.
type LogRedactor interface {
	// RedactLog — видимые записи; при ошибке записей нет вовсе.
	RedactLog(ctx context.Context, entries []Entry) ([]Entry, error)
}

// ActivityRights — права читающего ленту.
type ActivityRights interface {
	ProjectRights
	SeesAll(ctx context.Context) bool
}
