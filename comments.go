package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Правка и удаление комментариев; события — история, их не трогают. Прежний текст ложится в
// entry_revisions. По токену — только свои и не владельца; удалить любой может владелец.

// Revision — прежний текст комментария.
type Revision struct {
	Text   string `json:"text"`
	Author string `json:"author"` // кто правил или удалил
	At     string `json:"at"`
	Action string `json:"action"` // edit | delete
	// PurgedAt — владелец стёр этот текст навсегда (Text пуст).
	PurgedAt string `json:"purged_at,omitempty"`
}

func loadComment(q querier, id int64) (*Entry, int64, error) {
	var e Entry
	var task int64
	var edited, deleted, by sql.NullString
	err := q.QueryRow(`SELECT id, task_id, kind, author, text, at, edited_at, deleted_at, deleted_by FROM entries WHERE id = ?`, id).
		Scan(&e.ID, &task, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, notFound("log entry #%d", id)
	}
	if err != nil {
		return nil, 0, err
	}
	e.EditedAt, e.DeletedAt, e.DeletedBy = edited.String, deleted.String, by.String
	return &e, task, nil
}

// commentRights — можно ли автору author трогать комментарий e. anyAuthor —
// владелец в интерфейсе; del — удаление (владельцу можно любое).
func commentRights(e *Entry, author string, anyAuthor, del bool) error {
	if e.Kind != "comment" {
		return invalid("entry #%d is an event, not a comment: log events are neither edited nor deleted", e.ID)
	}
	if e.DeletedAt != "" {
		return invalid("comment #%d is already deleted", e.ID)
	}
	if anyAuthor {
		if del || e.Author == author {
			return nil
		}
		return forbidden("comment #%d was written by %s: you cannot edit someone else's words, but you can delete them", e.ID, e.Author)
	}
	if e.Author == owner {
		return forbidden("comment #%d belongs to the owner: it cannot be edited or deleted by token", e.ID)
	}
	if e.Author != author {
		return forbidden("comment #%d was written by %s: only they or the owner can edit or delete it", e.ID, e.Author)
	}
	return nil
}

// EditComment — новый текст комментария; прежний уходит в историю. Новые
// @упоминания будят упомянутых.
func (s *Store) EditComment(ctx context.Context, id int64, author, text string, anyAuthor bool) (*Entry, error) {
	if err := s.writeVia(ctx, "entries", id); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, invalid("comment is empty: to remove it, delete the comment")
	}
	if err := checkText("comment", text); err != nil {
		return nil, err
	}
	author = authorOr(author)
	var out *Entry
	err := s.write(ctx, func(tx *sql.Tx) error {
		e, task, err := loadComment(tx, id)
		if err != nil {
			return err
		}
		if err := commentRights(e, author, anyAuthor, false); err != nil {
			return err
		}
		if e.Text == text {
			out = e
			return nil
		}
		now := s.stamp()
		if _, err := tx.Exec(`INSERT INTO entry_revisions(entry_id, text, author, at, action) VALUES (?,?,?,?, 'edit')`, id, e.Text, author, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE entries SET text = ?, edited_at = ? WHERE id = ?`, text, now, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, task); err != nil {
			return err
		}
		if err := s.mentionTx(tx, task, id, author, text, e.Text); err != nil {
			return err
		}
		out, _, err = loadComment(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Revisions, err = s.revisionCount(ctx, id)
	return out, err
}

// DeleteComment — пометка «удалён»; текст уходит в историю, уведомления о
// нём — тоже (их текст больше нечем показать).
func (s *Store) DeleteComment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	if err := s.writeVia(ctx, "entries", id); err != nil {
		return err
	}
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		e, task, err := loadComment(tx, id)
		if err != nil {
			return err
		}
		if err := commentRights(e, author, anyAuthor, true); err != nil {
			return err
		}
		now := s.stamp()
		if _, err := tx.Exec(`INSERT INTO entry_revisions(entry_id, text, author, at, action) VALUES (?,?,?,?, 'delete')`, id, e.Text, author, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE entries SET text = '', deleted_at = ?, deleted_by = ? WHERE id = ?`, now, author, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM notifications WHERE entry_id = ?`, id); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, task)
		return err
	})
}

func (s *Store) revisionCount(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_revisions WHERE entry_id = ?`, id).Scan(&n)
	return n, err
}

// CommentHistory — комментарий и его прежние тексты, старые первыми.
func (s *Store) CommentHistory(ctx context.Context, id int64) (*Entry, []Revision, error) {
	if err := s.seeVia(ctx, "entries", id); err != nil {
		return nil, nil, err
	}
	e, _, err := loadComment(s.db, id)
	if err != nil {
		return nil, nil, err
	}
	revs, err := revisionsOf(s.db, id)
	if err != nil {
		return nil, nil, err
	}
	e.Revisions = len(revs)
	return e, revs, nil
}

func revisionsOf(q querier, id int64) ([]Revision, error) {
	rows, err := q.Query(`SELECT text, author, at, action, purged_at FROM entry_revisions WHERE entry_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Revision{}
	for rows.Next() {
		var r Revision
		var purged sql.NullString
		if err := rows.Scan(&r.Text, &r.Author, &r.At, &r.Action, &purged); err != nil {
			return nil, err
		}
		r.PurgedAt = purged.String
		out = append(out, r)
	}
	return out, rows.Err()
}

// PurgeCommentHistory — стереть прежние тексты комментария навсегда: секрет,
// попавший в комментарий, иначе жил бы в истории вечно. Только владелец в
// интерфейсе (проверка — в обработчике: по токену никогда).
func (s *Store) PurgeCommentHistory(ctx context.Context, id int64) (int, error) {
	if err := requireAdmin(ctx); err != nil {
		return 0, err
	}
	var n int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		e, task, err := loadComment(tx, id)
		if err != nil {
			return err
		}
		if e.Kind != "comment" {
			return invalid("entry #%d is an event: events have no history", id)
		}
		now := s.stamp()
		res, err := tx.Exec(`UPDATE entry_revisions SET text = '', purged_at = ?, purged_by = ? WHERE entry_id = ? AND purged_at IS NULL`, now, owner, id)
		if err != nil {
			return err
		}
		if n, _ = res.RowsAffected(); n == 0 {
			return invalid("comment #%d has no earlier texts — nothing to erase", id)
		}
		return s.logTx(tx, task, "event", owner, fmt.Sprintf("Владелец стёр историю комментария #%d навсегда: прежних текстов %d", id, n))
	})
	return int(n), err
}

// Activity — запись журнала вместе с задачей.
type Activity struct {
	Entry
	TaskID    int64  `json:"task_id"`
	TaskKey   string `json:"task_key,omitempty"`
	TaskTitle string `json:"task_title"`
	Project   string `json:"project"`
}

type ActivityFilter struct {
	Project string // ключ; пусто — все неархивные проекты (и задачи без проекта)
	Author  string
	Kind    string // comment | event; пусто — всё
	Before  int64  // записи старше этой (страница «дальше»)
	Limit   int
}

const activityMax = 200

// Activity — журнал задач проекта (или всех), свежее сверху. Архивный
// проект — только если назван явно. Текст удалённых комментариев не
// показывается.
func (s *Store) Activity(ctx context.Context, f ActivityFilter) ([]*Activity, bool, error) {
	lim := f.Limit
	if lim <= 0 || lim > activityMax {
		lim = 50
	}
	var cond []string
	var args []any
	if f.Project != "" {
		p, err := s.Project(ctx, f.Project)
		if err != nil {
			return nil, false, err
		}
		cond = append(cond, "t.project = ?")
		args = append(args, p.Key)
	} else {
		cond = append(cond, "NOT st.project_archived")
		if vis, va := visSQL(ctx, "t.project"); vis != "" {
			cond = append(cond, vis)
			args = append(args, va...)
		}
	}
	if a := strings.TrimSpace(f.Author); a != "" {
		cond = append(cond, "e.author = ?")
		args = append(args, normAssignee(a))
	}
	switch f.Kind {
	case "":
	case "comment", "event":
		cond = append(cond, "e.kind = ?")
		args = append(args, f.Kind)
	default:
		return nil, false, invalid("kind: comment or event, not %q", f.Kind)
	}
	if f.Before > 0 {
		cond = append(cond, "e.id < ?")
		args = append(args, f.Before)
	}
	q := `SELECT e.id, e.kind, e.author, e.text, e.at, e.edited_at, e.deleted_at, e.deleted_by,
		t.id, t.seq, st.project_prefix, t.title, COALESCE(t.project, '')
		FROM entries e JOIN tasks t ON t.id = e.task_id JOIN task_state st ON st.task_id = t.id
		WHERE ` + strings.Join(cond, " AND ") + ` ORDER BY e.id DESC LIMIT ` + strconv.Itoa(lim+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []*Activity{}
	for rows.Next() {
		var a Activity
		var edited, deleted, by sql.NullString
		var seq sql.NullInt64
		var prefix string
		if err := rows.Scan(&a.ID, &a.Kind, &a.Author, &a.Text, &a.At, &edited, &deleted, &by, &a.TaskID, &seq, &prefix, &a.TaskTitle, &a.Project); err != nil {
			return nil, false, err
		}
		a.EditedAt, a.DeletedAt, a.DeletedBy = edited.String, deleted.String, by.String
		if seq.Valid {
			a.TaskKey = taskKey(prefix, &seq.Int64)
		}
		out = append(out, &a)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > lim
	if more {
		out = out[:lim]
	}
	if principalOf(ctx) != nil && !isAdmin(ctx) {
		es := make([]Entry, len(out))
		for i, a := range out {
			es[i] = a.Entry
		}
		kept := map[int64]bool{}
		for _, e := range s.redactLog(ctx, es) {
			kept[e.ID] = true
		}
		vis := out[:0:0]
		for _, a := range out {
			if kept[a.ID] {
				vis = append(vis, a)
			}
		}
		out = vis
	}
	return out, more, nil
}
