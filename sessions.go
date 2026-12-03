package main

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

// sessionTTL — сколько живёт вход в браузере.
const sessionTTL = 30 * 24 * time.Hour

// SessionStore — где сервер помнит выданные сессии (Store, база).
type SessionStore interface {
	CreateSession(ctx context.Context, issued, expires time.Time) (string, error)
	SessionAlive(ctx context.Context, id string, now time.Time) bool
	RevokeSession(ctx context.Context, id string) error
}

func (s *Store) CreateSession(ctx context.Context, issued, expires time.Time) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	err := s.write(ctx, func(tx *sql.Tx) error {
		// Заодно — уборка истёкших.
		if _, err := tx.Exec(`DELETE FROM sessions WHERE expires_at < ?`, issued.UTC().Format(timeLayout)); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO sessions(id, created_at, expires_at) VALUES (?,?,?)`,
			id, issued.UTC().Format(timeLayout), expires.UTC().Format(timeLayout))
		return err
	})
	return id, err
}

func (s *Store) SessionAlive(ctx context.Context, id string, now time.Time) bool {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = ? AND expires_at > ?`,
		id, now.UTC().Format(timeLayout)).Scan(&n)
	return err == nil && n == 1
}

func (s *Store) RevokeSession(ctx context.Context, id string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, id)
		return err
	})
}
