package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// Сессии интерфейса. Cookie подписана и несёт номер сессии, время выдачи и срок; сама сессия — строка sessions.
// Выход удаляет строку, поэтому украденная cookie после выхода не работает, а истёкшая — и подавно.

// sessionRepo — чтение входов; пишет только sessionTx.
type sessionRepo struct{ q Querier }

type sessionTx struct {
	sessionRepo
	tx *sql.Tx
}

var (
	_ issue.SessionRepo = sessionRepo{}
	_ issue.SessionTx   = sessionTx{}
)

// SessionRepo — чтение входов для сервисного слоя.
func (s *Store) SessionRepo() issue.SessionRepo { return sessionRepo{s.DB} }

func (r sessionRepo) LiveSessionUser(ctx context.Context, id string, now time.Time) (int64, bool, error) {
	var uid int64
	err := r.q.QueryRowContext(ctx, `SELECT user_id FROM sessions WHERE id = ? AND expires_at > ? AND user_id IS NOT NULL`,
		id, now.UTC().Format(TimeLayout)).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return uid, err == nil, err
}

func (r sessionTx) InsertSession(ctx context.Context, s issue.Session) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO sessions(id, user_id, created_at, expires_at) VALUES (?,?,?,?)`,
		s.ID, s.UserID, s.CreatedAt.UTC().Format(TimeLayout), s.ExpiresAt.UTC().Format(TimeLayout))
	return err
}

func (r sessionTx) DeleteExpired(ctx context.Context, before time.Time) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, before.UTC().Format(TimeLayout))
	return err
}

func (r sessionTx) DeleteSession(ctx context.Context, id string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return err
}

func (r sessionTx) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}
