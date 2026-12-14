package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Комментарии: создание, правка со своей ревизией, удаление и стирание истории. События журнала —
// история, их не трогают. Прежний текст ложится в ревизии. По токену — только свои и не владельца;
// удалить любой может администратор в интерфейсе.

// Comment — запись журнала глазами правил комментариев.
type Comment struct {
	ID        int64
	Task      int64
	Kind      string
	Author    string
	Text      string
	DeletedAt string
}

// CommentAdded — итог создания комментария.
type CommentAdded struct {
	ID               int64
	Author, Text, At string
}

// CommentRepo — порт сценариев комментариев: права до единицы работы и сама единица.
type CommentRepo interface {
	// CheckWrite — запись в задачу: невидимая 404, у viewer 403.
	CheckWrite(ctx context.Context, task int64) error
	// CheckWriteEntry — то же для задачи, к которой относится запись журнала.
	CheckWriteEntry(ctx context.Context, entry int64) error
	RequireAdmin(ctx context.Context) error
	Write(ctx context.Context, fn func(CommentTx) error) error
}

// CommentTx — чтения и записи сценариев комментариев внутри единицы работы; решений в них нет.
type CommentTx interface {
	// Sink — запись комментария, события о стирании истории и упоминания.
	Sink
	Stamp() string
	// Entry — запись журнала с числом ревизий для ответа адаптера; тип знает адаптер.
	Entry(ctx context.Context, id int64) (any, error)
	// Comment — запись журнала; found == false — такой нет.
	Comment(ctx context.Context, id int64) (c *Comment, found bool, err error)
	// TouchAt сдвигает updated_at задачи; found == false — задачи нет.
	TouchAt(ctx context.Context, task int64, at string) (found bool, err error)
	AddRevision(ctx context.Context, entry int64, text, author, at, action string) error
	SetText(ctx context.Context, entry int64, text, at string) error
	MarkDeleted(ctx context.Context, entry int64, by, at string) error
	DropNotifications(ctx context.Context, entry int64) error
	// PurgeRevisions стирает тексты ещё не стёртых ревизий и возвращает их число.
	PurgeRevisions(ctx context.Context, entry int64, at string) (int64, error)
}

// CommentRights — можно ли автору author трогать комментарий c. anyAuthor — администратор в интерфейсе;
// del — удаление (администратору можно любое).
func CommentRights(c *Comment, author string, anyAuthor, del bool) error {
	if c.Kind != "comment" {
		return i18n.Invalid("err.comment.is_event", c.ID)
	}
	if c.DeletedAt != "" {
		return i18n.Invalid("err.comment.already_deleted", c.ID)
	}
	if anyAuthor {
		if del || c.Author == author {
			return nil
		}
		return i18n.Forbidden("err.comment.edit_other", c.ID, c.Author)
	}
	if c.Author == Owner {
		return i18n.Forbidden("err.comment.owner_token", c.ID)
	}
	if c.Author != author {
		return i18n.Forbidden("err.comment.edit_delete_other", c.ID, c.Author)
	}
	return nil
}

func loadComment(ctx context.Context, tx CommentTx, id int64) (*Comment, error) {
	c, found, err := tx.Comment(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.log_entry", id)
	}
	return c, nil
}

// AddComment пишет комментарий в журнал задачи; упомянутых будят.
func AddComment(ctx context.Context, r CommentRepo, task int64, author, text string) (*CommentAdded, error) {
	if err := r.CheckWrite(ctx, task); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, i18n.Invalid("err.comment.empty")
	}
	if err := CheckText(i18n.Key("err.w.comment"), text); err != nil {
		return nil, err
	}
	author = AuthorOr(author)
	var out *CommentAdded
	err := r.Write(ctx, func(tx CommentTx) error {
		found, err := tx.TouchAt(ctx, task, tx.Stamp())
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.ref", task)
		}
		c := &EntryAppended{Task: task, Author: author, Comment: text}
		out = &CommentAdded{Author: author, Text: text, At: tx.Stamp()}
		err = tx.Emit(ctx, c)
		out.ID = c.ID
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EditComment — новый текст комментария; прежний уходит в историю. Новые @упоминания будят упомянутых.
// Возвращает запись, прочитанную в той же единице работы.
func EditComment(ctx context.Context, r CommentRepo, id int64, author, text string, anyAuthor bool) (any, error) {
	if err := r.CheckWriteEntry(ctx, id); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, i18n.Invalid("err.comment.empty_edit")
	}
	if err := CheckText(i18n.Key("err.w.comment"), text); err != nil {
		return nil, err
	}
	author = AuthorOr(author)
	var out any
	err := r.Write(ctx, func(tx CommentTx) error {
		c, err := loadComment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := CommentRights(c, author, anyAuthor, false); err != nil {
			return err
		}
		if c.Text == text {
			out, err = tx.Entry(ctx, id)
			return err
		}
		now := tx.Stamp()
		if err := tx.AddRevision(ctx, id, c.Text, author, now, "edit"); err != nil {
			return err
		}
		if err := tx.SetText(ctx, id, text, now); err != nil {
			return err
		}
		if _, err := tx.TouchAt(ctx, c.Task, now); err != nil {
			return err
		}
		if err := tx.Emit(ctx, &Mentioned{Task: c.Task, Entry: id, Author: author, Text: text, Prev: c.Text}); err != nil {
			return err
		}
		out, err = tx.Entry(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteComment — пометка «удалён»; текст уходит в историю, уведомления о нём — тоже (их текст больше нечем показать).
func DeleteComment(ctx context.Context, r CommentRepo, id int64, author string, anyAuthor bool) error {
	if err := r.CheckWriteEntry(ctx, id); err != nil {
		return err
	}
	author = AuthorOr(author)
	return r.Write(ctx, func(tx CommentTx) error {
		c, err := loadComment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := CommentRights(c, author, anyAuthor, true); err != nil {
			return err
		}
		now := tx.Stamp()
		if err := tx.AddRevision(ctx, id, c.Text, author, now, "delete"); err != nil {
			return err
		}
		if err := tx.MarkDeleted(ctx, id, author, now); err != nil {
			return err
		}
		if err := tx.DropNotifications(ctx, id); err != nil {
			return err
		}
		_, err = tx.TouchAt(ctx, c.Task, now)
		return err
	})
}

// PurgeCommentHistory стирает прежние тексты комментария навсегда: секрет, попавший в комментарий, иначе
// жил бы в истории вечно. Только администратор в интерфейсе (по токену — никогда: проверка в обработчике).
func PurgeCommentHistory(ctx context.Context, r CommentRepo, id int64) (int, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
	var n int64
	err := r.Write(ctx, func(tx CommentTx) error {
		c, err := loadComment(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Kind != "comment" {
			return i18n.Invalid("err.comment.event_no_history", id)
		}
		n, err = tx.PurgeRevisions(ctx, id, tx.Stamp())
		if err != nil {
			return err
		}
		if n == 0 {
			return i18n.Invalid("err.comment.no_history", id)
		}
		return tx.Emit(ctx, &EntryAppended{Task: c.Task, Author: Owner, Event: Ev("ev.history_erased", id, int(n))})
	})
	return int(n), err
}
