package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// Выход удаляет строку sessions, поэтому украденная cookie после выхода не работает.

type sessionRepo struct{ q Querier }

type sessionTx struct {
	sessionRepo
	tx *sql.Tx
}

var (
	_ issue.SessionRepo = sessionRepo{}
	_ issue.SessionTx   = sessionTx{}
)

func (s *Store) SessionRepo() issue.SessionRepo { return sessionRepo{s.DB} }

func (r sessionRepo) LiveSession(ctx context.Context, id string, now time.Time) (issue.Session, bool, error) {
	s := issue.Session{ID: id}
	var created, expires string
	err := r.q.QueryRowContext(ctx, `SELECT user_id, created_at, expires_at FROM sessions WHERE id = ? AND expires_at > ? AND user_id IS NOT NULL`,
		id, now.UTC().Format(TimeLayout)).Scan(&s.UserID, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if s.CreatedAt, err = time.Parse(TimeLayout, created); err != nil {
		return s, false, err
	}
	s.ExpiresAt, err = time.Parse(TimeLayout, expires)
	return s, err == nil, err
}

func (r sessionTx) SetSessionExpiry(ctx context.Context, id string, expires time.Time) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE id = ?`, expires.UTC().Format(TimeLayout), id)
	return err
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

func (r sessionTx) DeleteOtherUserSessions(ctx context.Context, userID int64, keep string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, keep)
	return err
}

func (r sessionTx) CountWrongOnPending(ctx context.Context, id string) (int, error) {
	var n int
	err := r.tx.QueryRowContext(ctx, `UPDATE sessions SET wrong_codes = wrong_codes + 1 WHERE id = ? RETURNING wrong_codes`, id).Scan(&n)
	return n, err
}

func (r sessionTx) TakeSession(ctx context.Context, id string) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return oneRow(res, err)
}
