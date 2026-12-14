package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий уведомлений: единственное место, где пишутся строки notifications и watchers. Кого уведомлять,
// решает internal/issue; наблюдателей зовут триггеры базы.

func (p effectPorts) NotifyMention(ctx context.Context, who string, task, entry int64) error {
	_, err := p.tx.ExecContext(ctx, `INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'mention', ?)
		ON CONFLICT(who, entry_id) DO UPDATE SET kind = 'mention'`, who, task, entry, p.s.Stamp())
	return err
}

func (p effectPorts) NotifyWatch(ctx context.Context, who string, task, entry int64) error {
	_, err := p.tx.ExecContext(ctx, `INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'watch', ?) ON CONFLICT DO NOTHING`,
		who, task, entry, p.s.Stamp())
	return err
}

// dropEntryNotifications удаляет уведомления об удалённой записи журнала: их текст больше нечем показать.
func dropEntryNotifications(ctx context.Context, tx *sql.Tx, entry int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM notifications WHERE entry_id = ?`, entry)
	return err
}

// NotifyRepo — порт сценариев уведомлений.
func (s *Store) NotifyRepo() issue.NotifyRepo { return notifyRepo{s} }

type notifyRepo struct{ s *Store }

func (r notifyRepo) Addressee(ctx context.Context, who string) string { return WhoFor(ctx, who) }

func (r notifyRepo) CheckWrite(ctx context.Context, task int64) error {
	return r.s.canWriteTask(ctx, task)
}

// MarkRead отмечает прочитанными уведомления адресата: перечисленные или все. Чужие номера молча не
// трогаются — адресат в условии.
func (r notifyRepo) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	var n int64
	err := r.s.Write(ctx, func(tx *sql.Tx) error {
		q, args := markReadQuery(who, r.s.Stamp(), ids, all)
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return int(n), err
}

func markReadQuery(who, stamp string, ids []int64, all bool) (string, []any) {
	q := `UPDATE notifications SET read_at = ? WHERE who = ? AND read_at IS NULL`
	args := []any{stamp, who}
	if !all {
		// #nosec G202 -- плейсхолдеры по числу id
		q += ` AND id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	return q, args
}

// SetWatch подписывает или отписывает who и отдаёт наблюдателей.
func (r notifyRepo) SetWatch(ctx context.Context, taskID int64, who string, on bool) ([]Watcher, error) {
	var out []Watcher
	err := r.s.Write(ctx, func(tx *sql.Tx) error {
		var x int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM tasks WHERE id = ?`, taskID).Scan(&x); err != nil {
			if err == sql.ErrNoRows {
				return i18n.NotFound("err.nf.issue_id", taskID)
			}
			return err
		}
		var err error
		if on {
			_, err = tx.ExecContext(ctx, `INSERT INTO watchers(task_id, who, since) VALUES (?,?,?) ON CONFLICT DO NOTHING`, taskID, who, r.s.Stamp())
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM watchers WHERE task_id = ? AND who = ?`, taskID, who)
		}
		if err != nil {
			return err
		}
		out, err = watchersOf(ctx, tx, taskID)
		return err
	})
	return out, err
}
