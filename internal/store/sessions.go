package store

// Сессии интерфейса. Cookie подписана и несёт номер сессии, время выдачи и
// срок; сама сессия — строка в sessions. Выход удаляет строку, поэтому
// украденная cookie после выхода не работает, а истёкшая — и подавно.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"time"
)

// SessionTTL — сколько живёт вход в браузере.
const SessionTTL = 30 * 24 * time.Hour

// SessionStore — где сервер помнит выданные сессии (Store, база).
type SessionStore interface {
	CreateSession(ctx context.Context, userID int64, issued, expires time.Time) (string, error)
	// SessionUser — пользователь живой сессии; сессия отключённого пользователя мертва.
	SessionUser(ctx context.Context, id string, now time.Time) (*User, bool)
	RevokeSession(ctx context.Context, id string) error
}

func (s *Store) CreateSession(ctx context.Context, userID int64, issued, expires time.Time) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	err := s.Write(ctx, func(tx *sql.Tx) error {
		// Заодно — уборка истёкших.
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, issued.UTC().Format(TimeLayout)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions(id, user_id, created_at, expires_at) VALUES (?,?,?,?)`,
			id, userID, issued.UTC().Format(TimeLayout), expires.UTC().Format(TimeLayout))
		return err
	})
	return id, err
}

func (s *Store) SessionUser(ctx context.Context, id string, now time.Time) (*User, bool) {
	var uid int64
	err := s.DB.QueryRowContext(ctx, `SELECT user_id FROM sessions WHERE id = ? AND expires_at > ? AND user_id IS NOT NULL`,
		id, now.UTC().Format(TimeLayout)).Scan(&uid)
	if err != nil {
		return nil, false
	}
	u, err := s.UserByID(ctx, uid)
	if err != nil || u.Disabled {
		return nil, false
	}
	return u, true
}

func (s *Store) RevokeSession(ctx context.Context, id string) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
		return err
	})
}
