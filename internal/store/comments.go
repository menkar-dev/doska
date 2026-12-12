package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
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

func loadComment(q Querier, id int64) (*Entry, int64, error) {
	var e Entry
	var task int64
	var edited, deleted, by sql.NullString
	err := q.QueryRow(`SELECT id, task_id, kind, author, text, at, edited_at, deleted_at, deleted_by FROM entries WHERE id = ?`, id).
		Scan(&e.ID, &task, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, i18n.NotFound("err.nf.log_entry", id)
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
		return i18n.Invalid("err.comment.is_event", e.ID)
	}
	if e.DeletedAt != "" {
		return i18n.Invalid("err.comment.already_deleted", e.ID)
	}
	if anyAuthor {
		if del || e.Author == author {
			return nil
		}
		return i18n.Forbidden("err.comment.edit_other", e.ID, e.Author)
	}
	if e.Author == Owner {
		return i18n.Forbidden("err.comment.owner_token", e.ID)
	}
	if e.Author != author {
		return i18n.Forbidden("err.comment.edit_delete_other", e.ID, e.Author)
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
		return nil, i18n.Invalid("err.comment.empty_edit")
	}
	if err := issue.CheckText(i18n.Key("err.w.comment"), text); err != nil {
		return nil, err
	}
	author = authorOr(author)
	var out *Entry
	err := s.Write(ctx, func(tx *sql.Tx) error {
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
		now := s.Stamp()
		if _, err := tx.Exec(`INSERT INTO entry_revisions(entry_id, text, author, at, action) VALUES (?,?,?,?, 'edit')`, id, e.Text, author, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE entries SET text = ?, edited_at = ? WHERE id = ?`, text, now, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, task); err != nil {
			return err
		}
		if err := s.effects(tx).Emit(&issue.Mentioned{Task: task, Entry: id, Author: author, Text: text, Prev: e.Text}); err != nil {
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
	return s.Write(ctx, func(tx *sql.Tx) error {
		e, task, err := loadComment(tx, id)
		if err != nil {
			return err
		}
		if err := commentRights(e, author, anyAuthor, true); err != nil {
			return err
		}
		now := s.Stamp()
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
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_revisions WHERE entry_id = ?`, id).Scan(&n)
	return n, err
}

// CommentHistory — комментарий и его прежние тексты, старые первыми.
func (s *Store) CommentHistory(ctx context.Context, id int64) (*Entry, []Revision, error) {
	if err := s.seeVia(ctx, "entries", id); err != nil {
		return nil, nil, err
	}
	e, _, err := loadComment(s.DB, id)
	if err != nil {
		return nil, nil, err
	}
	revs, err := revisionsOf(s.DB, id)
	if err != nil {
		return nil, nil, err
	}
	e.Revisions = len(revs)
	return e, revs, nil
}

func revisionsOf(q Querier, id int64) ([]Revision, error) {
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
	if err := RequireAdmin(ctx); err != nil {
		return 0, err
	}
	var n int64
	err := s.Write(ctx, func(tx *sql.Tx) error {
		e, task, err := loadComment(tx, id)
		if err != nil {
			return err
		}
		if e.Kind != "comment" {
			return i18n.Invalid("err.comment.event_no_history", id)
		}
		now := s.Stamp()
		res, err := tx.Exec(`UPDATE entry_revisions SET text = '', purged_at = ?, purged_by = ? WHERE entry_id = ? AND purged_at IS NULL`, now, Owner, id)
		if err != nil {
			return err
		}
		if n, _ = res.RowsAffected(); n == 0 {
			return i18n.Invalid("err.comment.no_history", id)
		}
		return s.logTx(tx, task, Owner, ev("ev.history_erased", id, int(n)))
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
	// Постраничный режим REST: Limit уже проверен (без потолка), After/Asc — keyset по id,
	// LastID — id последней выбранной записи до скрытия (по нему строится курсор), Total — число
	// записей без курсора (-1, если читающему его знать нельзя).
	Page   bool
	After  int64
	Asc    bool
	LastID *int64
	Total  *int
}

const activityMax = 200

// Activity — журнал задач проекта (или всех), свежее сверху. Архивный
// проект — только если назван явно. Текст удалённых комментариев не
// показывается.
func (s *Store) Activity(ctx context.Context, f ActivityFilter) ([]*Activity, bool, error) {
	lim := f.Limit
	if !f.Page && (lim <= 0 || lim > activityMax) {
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
		if vis, va := VisSQL(ctx, "t.project"); vis != "" {
			cond = append(cond, vis)
			args = append(args, va...)
		}
	}
	if a := strings.TrimSpace(f.Author); a != "" {
		cond = append(cond, "e.author = ?")
		args = append(args, NormAssignee(a))
	}
	switch f.Kind {
	case "":
	case "comment", "event":
		cond = append(cond, "e.kind = ?")
		args = append(args, f.Kind)
	default:
		return nil, false, i18n.Invalid("err.comment.kind", f.Kind)
	}
	from := ` FROM entries e JOIN tasks t ON t.id = e.task_id JOIN task_state st ON st.task_id = t.id WHERE `
	if f.Total != nil {
		*f.Total = -1
		if PrincipalOf(ctx) == nil || IsAdmin(ctx) {
			if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from+strings.Join(cond, " AND "), args...).Scan(f.Total); err != nil {
				return nil, false, err
			}
		}
	}
	order := "DESC"
	if f.Asc {
		order = "ASC"
	}
	if f.After > 0 {
		op := "<"
		if f.Asc {
			op = ">"
		}
		cond = append(cond, "e.id "+op+" ?")
		args = append(args, f.After)
	}
	if f.Before > 0 {
		cond = append(cond, "e.id < ?")
		args = append(args, f.Before)
	}
	// #nosec G202 -- cond — константы с плейсхолдерами, order/op — выбор из двух литералов, lim — int
	q := `SELECT e.id, e.kind, e.author, e.text, e.at, e.edited_at, e.deleted_at, e.deleted_by, e.key, e.args,
		t.id, t.seq, st.project_prefix, t.title, COALESCE(t.project, '')
		` + from + strings.Join(cond, " AND ") + ` ORDER BY e.id ` + order + ` LIMIT ` + strconv.Itoa(lim+1)
	rd := s.renderer(ctx)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []*Activity{}
	for rows.Next() {
		var a Activity
		var edited, deleted, by, key, args sql.NullString
		var seq sql.NullInt64
		var prefix string
		if err := rows.Scan(&a.ID, &a.Kind, &a.Author, &a.Text, &a.At, &edited, &deleted, &by, &key, &args, &a.TaskID, &seq, &prefix, &a.TaskTitle, &a.Project); err != nil {
			return nil, false, err
		}
		a.EditedAt, a.DeletedAt, a.DeletedBy = edited.String, deleted.String, by.String
		rd.fill(&a.Entry, key, args)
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
	if f.LastID != nil && len(out) > 0 {
		*f.LastID = out[len(out)-1].ID
	}
	if PrincipalOf(ctx) != nil && !IsAdmin(ctx) {
		es := make([]Entry, len(out))
		for i, a := range out {
			es[i] = a.Entry
		}
		kept := map[int64]bool{}
		for _, e := range s.RedactLog(ctx, es) {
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
