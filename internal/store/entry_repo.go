package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type (
	Entry          = issue.Entry
	Revision       = issue.Revision
	Activity       = issue.Activity
	ActivityFilter = issue.ActivityFilter
	actChange      = issue.EntryChange
)

const entryCols = `SELECT id, task_id, kind, author, text, at, edited_at, deleted_at, deleted_by FROM entries WHERE id = ?`

type entryRepo struct{ q Querier }

type entryTx struct {
	entryRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.EntryRepo = entryRepo{}
	_ issue.EntryTx   = entryTx{}
)

func (s *Store) EntryRepo() issue.EntryRepo { return entryRepo{q: s.DB} }

func (s *Store) entryTx(tx *sql.Tx) entryTx { return entryTx{entryRepo{q: tx}, tx, s.Stamp} }

func (s *Store) CommentUnits() issue.CommentUnits { return commentUnits{s} }

func (r entryRepo) Entry(ctx context.Context, id int64) (*issue.Entry, bool, error) {
	e := &issue.Entry{}
	var edited, deleted, by sql.NullString
	err := r.q.QueryRowContext(ctx, entryCols, id).
		Scan(&e.ID, &e.Task, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	e.EditedAt, e.DeletedAt, e.DeletedBy = edited.String, deleted.String, by.String
	return e, true, nil
}

func (r entryRepo) RevisionCount(ctx context.Context, id int64) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_revisions WHERE entry_id = ?`, id).Scan(&n)
	return n, err
}

func (r entryRepo) Revisions(ctx context.Context, id int64) ([]issue.Revision, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT text, author, at, action, purged_at FROM entry_revisions WHERE entry_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []issue.Revision{}
	for rows.Next() {
		var rev issue.Revision
		var purged sql.NullString
		if err := rows.Scan(&rev.Text, &rev.Author, &rev.At, &rev.Action, &purged); err != nil {
			return nil, err
		}
		rev.PurgedAt = purged.String
		out = append(out, rev)
	}
	return out, rows.Err()
}

func (r entryRepo) TaskEntries(ctx context.Context, task int64) ([]issue.Entry, error) {
	log := []issue.Entry{}
	rd := newRenderer(ctx, r.q)
	rows, err := r.q.QueryContext(ctx, `SELECT id, kind, author, text, at, edited_at, deleted_at, deleted_by, key, args FROM entries WHERE task_id = ? ORDER BY id`, task)
	if err != nil {
		return nil, err
	}
	var touched []int
	for rows.Next() {
		var e issue.Entry
		var edited, deleted, by, key, args sql.NullString
		if err := rows.Scan(&e.ID, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by, &key, &args); err != nil {
			rows.Close()
			return nil, err
		}
		rd.fill(&e, key, args)
		e.EditedAt, e.DeletedAt, e.DeletedBy = edited.String, deleted.String, by.String
		if e.EditedAt != "" || e.DeletedAt != "" {
			touched = append(touched, len(log))
		}
		log = append(log, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, i := range touched {
		if log[i].History, err = r.Revisions(ctx, log[i].ID); err != nil {
			return nil, err
		}
		log[i].Revisions = len(log[i].History)
	}
	return log, nil
}

func (r entryRepo) Feed(ctx context.Context, f issue.FeedQuery) ([]*issue.Activity, int, error) {
	var cond []string
	var args []any
	if f.Project != "" {
		cond = append(cond, "t.project = ?")
		args = append(args, f.Project)
	} else {
		cond = append(cond, "NOT st.project_archived")
		if vis, va := VisSQL(ctx, "t.project"); vis != "" {
			cond = append(cond, vis)
			args = append(args, va...)
		}
	}
	if f.Author != "" {
		cond = append(cond, "e.author = ?")
		args = append(args, f.Author)
	}
	if f.Kind != "" {
		cond = append(cond, "e.kind = ?")
		args = append(args, f.Kind)
	}
	from := ` FROM entries e JOIN tasks t ON t.id = e.task_id JOIN task_state st ON st.task_id = t.id WHERE `
	total := -1
	if f.Total {
		if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*)`+from+strings.Join(cond, " AND "), args...).Scan(&total); err != nil {
			return nil, 0, err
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
	// #nosec G202 -- cond — константы с плейсхолдерами, order/op — выбор из двух литералов, Limit — int
	q := `SELECT e.id, e.kind, e.author, e.text, e.at, e.edited_at, e.deleted_at, e.deleted_by, e.key, e.args,
		t.id, t.seq, st.project_prefix, t.title, COALESCE(t.project, '')
		` + from + strings.Join(cond, " AND ") + ` ORDER BY e.id ` + order + ` LIMIT ` + strconv.Itoa(f.Limit)
	rd := newRenderer(ctx, r.q)
	rows, err := r.q.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*issue.Activity{}
	for rows.Next() {
		var a issue.Activity
		var edited, deleted, by, key, args sql.NullString
		var seq sql.NullInt64
		var prefix string
		if err := rows.Scan(&a.ID, &a.Kind, &a.Author, &a.Text, &a.At, &edited, &deleted, &by, &key, &args, &a.TaskID, &seq, &prefix, &a.TaskTitle, &a.Project); err != nil {
			return nil, 0, err
		}
		a.EditedAt, a.DeletedAt, a.DeletedBy = edited.String, deleted.String, by.String
		rd.fill(&a.Entry, key, args)
		if seq.Valid {
			a.TaskKey = taskKey(prefix, &seq.Int64)
		}
		out = append(out, &a)
	}
	return out, total, rows.Err()
}

// AppendEvent — событие журнала: ключ и аргументы, а в text — запасной текст на языке по умолчанию.
func (t entryTx) AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error) {
	return InsertID(ctx, t.tx, `INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', ?, ?, ?, ?, ?)`,
		task, author, evPlain(e), t.stamp(), e.Key, marshalArgs(ctx, t.tx, e.Args))
}

// Номера статусов в аргументах не ищутся: только тексты.
func (t entryTx) AppendImported(ctx context.Context, author string, events []issue.ImportEvent) error {
	at := t.stamp()
	for part := range slices.Chunk(events, batchRows) {
		args := make([]any, 0, len(part)*6)
		for _, x := range part {
			args = append(args, x.Task, author, evPlain(x.Event), at, x.Event.Key, marshalArgs(ctx, t.tx, x.Event.Args))
		}
		rows := strings.TrimSuffix(strings.Repeat("(?, 'event', ?, ?, ?, ?, ?),", len(part)), ",")
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES `+rows, args...); err != nil {
			return err
		}
	}
	return nil
}

func (t entryTx) AppendReturning(ctx context.Context, author string, events []issue.ImportEvent) ([]int64, error) {
	ids := make([]int64, 0, len(events))
	for _, x := range events {
		id, err := t.AppendEvent(ctx, x.Task, author, x.Event)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// AppendImportedComments — комментарии с временем из источника, пачками в порядке строк.
func (t entryTx) AppendImportedComments(ctx context.Context, author string, comments []issue.ImportEntry) error {
	for part := range slices.Chunk(comments, batchRows) {
		args := make([]any, 0, len(part)*4)
		for _, c := range part {
			args = append(args, c.Task, author, c.Text, c.At)
		}
		rows := strings.TrimSuffix(strings.Repeat("(?, 'comment', ?, ?, ?),", len(part)), ",")
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at) VALUES `+rows, args...); err != nil {
			return err
		}
	}
	return nil
}

func (t entryTx) AppendComment(ctx context.Context, task int64, author, text string) (int64, error) {
	return InsertID(ctx, t.tx, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'comment', ?, ?, ?)`,
		task, author, text, t.stamp())
}

func (t entryTx) AddRevision(ctx context.Context, entry int64, text, author, at, action string) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO entry_revisions(entry_id, text, author, at, action) VALUES (?,?,?,?,?)`, entry, text, author, at, action)
	return err
}

func (t entryTx) SetText(ctx context.Context, entry int64, text, at string) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE entries SET text = ?, edited_at = ? WHERE id = ?`, text, at, entry)
	return err
}

func (t entryTx) MarkDeleted(ctx context.Context, entry int64, by, at string) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE entries SET text = '', deleted_at = ?, deleted_by = ? WHERE id = ?`, at, by, entry)
	return err
}

func (t entryTx) PurgeRevisions(ctx context.Context, entry int64, at string) (int64, error) {
	res, err := t.tx.ExecContext(ctx, `UPDATE entry_revisions SET text = '', purged_at = ?, purged_by = ? WHERE entry_id = ? AND purged_at IS NULL`, at, Owner(), entry)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

type commentUnits struct{ s *Store }

func (r commentUnits) Write(ctx context.Context, fn func(issue.CommentUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(commentUnit{r.s, tx}) })
}

type commentUnit struct {
	s  *Store
	tx *sql.Tx
}

var _ issue.CommentUnit = commentUnit{}

func (u commentUnit) EntryTx() issue.EntryTx { return u.s.entryTx(u.tx) }

func (u commentUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (u commentUnit) Stamp() string { return u.s.Stamp() }

func (u commentUnit) TouchAt(ctx context.Context, task int64, at string) (bool, error) {
	return u.s.taskTx(u.tx, u.tx).TouchAt(ctx, task, at)
}

func (u commentUnit) DropNotifications(ctx context.Context, entry int64) error {
	return u.s.notificationTx(u.tx).DropEntry(ctx, entry)
}

// rewriteFieldKeys changes the field key of the history lines whose arguments contain part.
func (r fieldTx) rewriteFieldKeys(ctx context.Context, part string, next func(string) string) error {
	rows, err := r.tx.QueryContext(ctx, `SELECT id, key, args FROM entries
		WHERE key IN ('ev.cf', 'ev.cf_text', ?) AND strpos(args, ?) > 0`, i18n.EvJoinKey, part)
	if err != nil {
		return err
	}
	defer rows.Close()
	type line struct {
		id        int64
		key, args string
	}
	var lines []line
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.id, &l.key, &l.args); err != nil {
			return err
		}
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, l := range lines {
		var args []any
		dec := json.NewDecoder(strings.NewReader(l.args))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil {
			return fmt.Errorf("entries.args of %d: %w", l.id, err)
		}
		renameFieldKeys(l.key, args, next)
		b, err := json.Marshal(args)
		if err != nil {
			return err
		}
		if string(b) == l.args {
			continue
		}
		if _, err := r.tx.ExecContext(ctx, `UPDATE entries SET args = ? WHERE id = ?`, string(b), l.id); err != nil {
			return err
		}
	}
	return nil
}

// the key is the last argument of both field events; a joined event holds them encoded
func renameFieldKeys(event string, args []any, next func(string) string) {
	switch event {
	case "ev.cf", "ev.cf_text":
		if n := len(args); n > 0 {
			if key, ok := args[n-1].(string); ok {
				args[n-1] = next(key)
			}
		}
	case i18n.EvJoinKey:
		for _, a := range args {
			if m, ok := a.(map[string]any); ok && m["$"] == "m" {
				sub, _ := m["k"].(string)
				list, _ := m["a"].([]any)
				renameFieldKeys(sub, list, next)
			}
		}
	}
}
