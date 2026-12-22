package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Комментарии: создание, правка со своей ревизией, удаление и стирание истории. События журнала —
// история, их не трогают. Прежний текст ложится в ревизии. По токену — только свои и не владельца;
// удалить любой может администратор в интерфейсе. Права на задачу и администратора проверяет сервис до сценария.

// CommentAdded — итог создания комментария.
type CommentAdded struct {
	ID               int64
	Author, Text, At string
}

// Entry — запись журнала о только что созданном комментарии.
func (c *CommentAdded) Entry() *Entry {
	return &Entry{ID: c.ID, Kind: "comment", Author: c.Author, Text: c.Text, At: c.At}
}

// CommentRights — можно ли автору author трогать комментарий c. anyAuthor — администратор в интерфейсе;
// del — удаление (администратору можно любое).
func CommentRights(c *Entry, author string, anyAuthor, del bool) error {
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
	if c.Author == Owner() {
		return i18n.Forbidden("err.comment.owner_token", c.ID)
	}
	if c.Author != author {
		return i18n.Forbidden("err.comment.edit_delete_other", c.ID, c.Author)
	}
	return nil
}

// AddComment пишет комментарий в журнал задачи; упомянутых будят.
func AddComment(ctx context.Context, u CommentUnits, task int64, author, text string) (*CommentAdded, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, i18n.Invalid("err.comment.empty")
	}
	if err := CheckText(i18n.Key("err.w.comment"), text); err != nil {
		return nil, err
	}
	author = AuthorOr(author)
	var out *CommentAdded
	err := u.Write(ctx, func(tx CommentUnit) error {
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
// seen — см. CheckSeen. Возвращает запись, прочитанную в той же единице работы.
func EditComment(ctx context.Context, u CommentUnits, id int64, author, text string, seen map[string]string, anyAuthor bool) (*Entry, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, i18n.Invalid("err.comment.empty_edit")
	}
	if err := CheckText(i18n.Key("err.w.comment"), text); err != nil {
		return nil, err
	}
	author = AuthorOr(author)
	var out *Entry
	err := u.Write(ctx, func(tx CommentUnit) error {
		log := tx.EntryTx()
		c, err := LoadEntry(ctx, log, id)
		if err != nil {
			return err
		}
		if err := CommentRights(c, author, anyAuthor, false); err != nil {
			return err
		}
		if err := CheckSeen(seen, map[string]string{"text": c.Text}); err != nil {
			return err
		}
		if c.Text == text {
			out, err = EntryWithRevisions(ctx, log, id)
			return err
		}
		now := tx.Stamp()
		if err := log.AddRevision(ctx, id, c.Text, author, now, "edit"); err != nil {
			return err
		}
		if err := log.SetText(ctx, id, text, now); err != nil {
			return err
		}
		if _, err := tx.TouchAt(ctx, c.Task, now); err != nil {
			return err
		}
		if err := tx.Emit(ctx, &Mentioned{Task: c.Task, Entry: id, Author: author, Text: text, Prev: c.Text}); err != nil {
			return err
		}
		out, err = EntryWithRevisions(ctx, log, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteComment — пометка «удалён»; текст уходит в историю, уведомления о нём — тоже (их текст больше нечем показать).
func DeleteComment(ctx context.Context, u CommentUnits, id int64, author string, anyAuthor bool) error {
	author = AuthorOr(author)
	return u.Write(ctx, func(tx CommentUnit) error {
		log := tx.EntryTx()
		c, err := LoadEntry(ctx, log, id)
		if err != nil {
			return err
		}
		if err := CommentRights(c, author, anyAuthor, true); err != nil {
			return err
		}
		now := tx.Stamp()
		if err := log.AddRevision(ctx, id, c.Text, author, now, "delete"); err != nil {
			return err
		}
		if err := log.MarkDeleted(ctx, id, author, now); err != nil {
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
func PurgeCommentHistory(ctx context.Context, u CommentUnits, id int64) (int, error) {
	var n int64
	err := u.Write(ctx, func(tx CommentUnit) error {
		log := tx.EntryTx()
		c, err := LoadEntry(ctx, log, id)
		if err != nil {
			return err
		}
		if c.Kind != "comment" {
			return i18n.Invalid("err.comment.event_no_history", id)
		}
		n, err = log.PurgeRevisions(ctx, id, tx.Stamp())
		if err != nil {
			return err
		}
		if n == 0 {
			return i18n.Invalid("err.comment.no_history", id)
		}
		return tx.Emit(ctx, &EntryAppended{Task: c.Task, Author: Owner(), Event: Ev("ev.history_erased", id, int(n))})
	})
	return int(n), err
}
