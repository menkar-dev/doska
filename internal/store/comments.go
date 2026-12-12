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

// Чтения комментариев и их истории; создание, правка, удаление и стирание истории — в internal/issue,
// записи строк — в social_repo.go.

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
	e, task, found, err := commentRow(q, id)
	if err != nil {
		return nil, 0, err
	}
	if !found {
		return nil, 0, i18n.NotFound("err.nf.log_entry", id)
	}
	return e, task, nil
}

func commentRow(q Querier, id int64) (e *Entry, task int64, found bool, err error) {
	e = &Entry{}
	var edited, deleted, by sql.NullString
	err = q.QueryRow(`SELECT id, task_id, kind, author, text, at, edited_at, deleted_at, deleted_by FROM entries WHERE id = ?`, id).
		Scan(&e.ID, &task, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	e.EditedAt, e.DeletedAt, e.DeletedBy = edited.String, deleted.String, by.String
	return e, task, true, nil
}

// CommentEntry — запись журнала с числом ревизий.
func (s *Store) CommentEntry(ctx context.Context, id int64) (*Entry, error) {
	if err := s.seeVia(ctx, "entries", id); err != nil {
		return nil, err
	}
	e, _, err := loadComment(s.DB, id)
	if err != nil {
		return nil, err
	}
	e.Revisions, err = s.revisionCount(ctx, id)
	return e, err
}

// NewEntry — запись журнала о только что созданном комментарии.
func NewEntry(c *issue.CommentAdded) *Entry {
	return &Entry{ID: c.ID, Kind: "comment", Author: c.Author, Text: c.Text, At: c.At}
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
