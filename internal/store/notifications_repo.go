package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// Database triggers add the watchers: author, assignee and commenters.

type (
	Notification = issue.Notification
	Watcher      = issue.Watcher
)

const NotifyMax = issue.NotifyMax

type notificationRepo struct{ q Querier }

type notificationTx struct {
	notificationRepo
	tx    *sql.Tx
	s     *Store
	stamp func() string
}

var (
	_ issue.NotificationRepo = notificationRepo{}
	_ issue.NotificationTx   = notificationTx{}
)

func (s *Store) NotificationRepo() issue.NotificationRepo { return notificationRepo{s.DB} }

func (s *Store) notificationTx(tx *sql.Tx) notificationTx {
	return notificationTx{notificationRepo{tx}, tx, s, s.Stamp}
}

func (s *Store) NotificationUnits() issue.NotificationUnits { return notificationUnits{s} }

type notificationUnits struct{ s *Store }

func (u notificationUnits) Write(ctx context.Context, fn func(issue.NotificationTx) error) error {
	return u.s.Write(ctx, func(tx Tx) error { return fn(u.s.notificationTx(tx)) })
}

func (notificationRepo) Addressee(ctx context.Context, who string) string { return WhoFor(ctx, who) }

func (r notificationRepo) Unread(ctx context.Context, who string) (int, error) {
	var n int
	q, args := `SELECT COUNT(*) FROM notifications n JOIN tasks t ON t.id = n.task_id WHERE n.who = ? AND n.read_at IS NULL`, []any{who}
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		q += ` AND ` + vis
		args = append(args, va...)
	}
	err := r.q.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

func (r notificationRepo) Notifications(ctx context.Context, f issue.NotifyQuery) ([]*issue.Notification, int, error) {
	from := ` FROM notifications n JOIN tasks t ON t.id = n.task_id JOIN task_state st ON st.task_id = t.id JOIN entries e ON e.id = n.entry_id
		WHERE n.who = ?`
	qargs := []any{f.Who}
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		from += ` AND ` + vis
		qargs = append(qargs, va...)
	}
	if f.UnreadOnly {
		from += ` AND n.read_at IS NULL`
	}
	total := -1
	if f.Total {
		if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*)`+from, qargs...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	q := `SELECT n.id, n.kind, n.task_id, t.seq, st.project_prefix, t.title, n.entry_id, e.kind, e.author, e.text, e.key, e.args, n.at, n.read_at IS NOT NULL` + from
	order := "DESC"
	if f.Asc {
		order = "ASC"
	}
	if f.After > 0 {
		op := "<"
		if f.Asc {
			op = ">"
		}
		q += ` AND n.id ` + op + ` ?`
		qargs = append(qargs, f.After)
	}
	q += ` ORDER BY n.id ` + order + ` LIMIT ?`
	rd := newRenderer(ctx, r.q) // before the query: on one connection, reading workflows under open rows would hang
	rows, err := r.q.QueryContext(ctx, q, append(qargs, f.Limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*issue.Notification{}
	for rows.Next() {
		var n issue.Notification
		var seq sql.NullInt64
		var prefix string
		var key, args sql.NullString
		if err := rows.Scan(&n.ID, &n.Kind, &n.TaskID, &seq, &prefix, &n.TaskTitle, &n.EntryID, &n.EntryKind, &n.Author, &n.Text, &key, &args, &n.At, &n.Read); err != nil {
			return nil, 0, err
		}
		if n.EntryKind == "event" {
			n.Text = rd.text(key.String, args.String, n.Text)
		}
		if seq.Valid {
			n.TaskKey = taskKey(prefix, &seq.Int64)
		}
		out = append(out, &n)
	}
	return out, total, rows.Err()
}

func (r notificationRepo) Watchers(ctx context.Context, task int64, first string) ([]issue.Watcher, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT who, since FROM watchers WHERE task_id = ? ORDER BY who <> ?, since, who`, task, first)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []issue.Watcher{}
	for rows.Next() {
		var w issue.Watcher
		if err := rows.Scan(&w.Who, &w.Since); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (t notificationTx) TaskExists(ctx context.Context, task int64) (bool, error) {
	var x int
	err := t.tx.QueryRowContext(ctx, `SELECT 1 FROM tasks WHERE id = ?`, task).Scan(&x)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (t notificationTx) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	q, args := markReadQuery(who, t.stamp(), ids, all)
	// invisible ones are left unmarked: their count in the answer would reveal them
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		q += ` AND task_id IN (SELECT t.id FROM tasks t WHERE ` + vis + `)`
		args = append(args, va...)
	}
	res, err := t.tx.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func markReadQuery(who, stamp string, ids []int64, all bool) (string, []any) {
	q := `UPDATE notifications SET read_at = ? WHERE who = ? AND read_at IS NULL`
	args := []any{stamp, who}
	if !all {
		// #nosec G202 -- placeholders for the ids
		q += ` AND id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	return q, args
}

func (t notificationTx) AddWatcher(ctx context.Context, task int64, who string) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO watchers(task_id, who, since) VALUES (?,?,?) ON CONFLICT DO NOTHING`, task, who, t.stamp())
	return err
}

func (t notificationTx) RemoveWatcher(ctx context.Context, task int64, who string) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM watchers WHERE task_id = ? AND who = ?`, task, who)
	return err
}

func (t notificationTx) RemoveImportWatchers(ctx context.Context, tasks []int64) error {
	for part := range slices.Chunk(tasks, batchRows) {
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM watchers WHERE task_id IN (`+marks(len(part))+`)`, int64Args(nil, part)...); err != nil {
			return err
		}
	}
	return nil
}

func (t notificationTx) DropEntries(ctx context.Context, entries []int64) error {
	for part := range slices.Chunk(entries, batchRows) {
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM notifications WHERE entry_id IN (`+marks(len(part))+`)`, int64Args(nil, part)...); err != nil {
			return err
		}
	}
	return nil
}

func (t notificationTx) Prune(ctx context.Context, readDays, unreadDays int, owner string) (int, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM notifications WHERE (read_at IS NOT NULL AND read_at < ?)
		OR (read_at IS NULL AND who <> ? AND at < ?)`,
		t.s.Now().UTC().AddDate(0, 0, -readDays).Format(TimeLayout), owner,
		t.s.Now().UTC().AddDate(0, 0, -unreadDays).Format(TimeLayout))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (t notificationTx) Mention(ctx context.Context, who string, task, entry int64) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'mention', ?)
		ON CONFLICT(who, entry_id) DO UPDATE SET kind = 'mention'`, who, task, entry, t.stamp())
	return err
}

func (t notificationTx) Watch(ctx context.Context, who string, task, entry int64) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'watch', ?) ON CONFLICT DO NOTHING`,
		who, task, entry, t.stamp())
	return err
}

func (t notificationTx) DropEntry(ctx context.Context, entry int64) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM notifications WHERE entry_id = ?`, entry)
	return err
}

func notifyOwnerComments(ctx context.Context, q *sql.Tx, owner, project string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO notifications(who, task_id, entry_id, kind, at)
		SELECT CAST(? AS text), e.task_id, e.id, CASE WHEN e.text LIKE '%@owner%' THEN 'mention' ELSE 'watch' END, e.at
		FROM entries e JOIN tasks t ON t.id = e.task_id
		WHERE t.project = ? AND e.kind = 'comment' AND (e.text LIKE '%@owner%' OR t.assignee = ?)`, owner, project, owner)
	return err
}
