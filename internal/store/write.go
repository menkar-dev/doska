package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

var ErrNewerSchema = errors.New("the database schema is newer than this binary")

type Tx = *sql.Tx

// Писатели идут строго по одному, поэтому проверка цикла связей и вставка видят одно состояние, а повторять после serialization failure не нужно; читатели блокировку не берут.
// Второй экземпляр на той же базе запускать нельзя: уборка вложений гонится с Attach.
func beginWrite(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(?)`, pgLockWrite); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// Снимки burndown и flow — до фиксации, той же транзакцией.
func (s *Store) Write(ctx context.Context, fn func(tx Tx) error) error {
	var run issue.RuleRun
	// Deferred first, so it runs after the lock is free: End writes on its own.
	defer func() {
		if run != nil {
			run.End(context.WithoutCancel(ctx))
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rules != nil {
		if run = s.rules.Begin(); run != nil {
			s.session = run
			defer func() { s.session = nil }()
		}
	}
	tx, err := beginWrite(ctx, s.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := issue.RunGuards(ctx, taskRepo{q: tx}); err != nil {
		return err
	}
	var rev0 int64
	if err := tx.QueryRowContext(ctx, `SELECT n FROM flow_rev`).Scan(&rev0); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := s.snapBurndown(ctx, tx); err != nil {
		return err
	}
	var rev1 int64
	if err := tx.QueryRowContext(ctx, `SELECT n FROM flow_rev`).Scan(&rev1); err != nil {
		return err
	}
	if rev1 != rev0 {
		if err := s.snapFlow(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type execer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func StringList(ctx context.Context, q Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// InsertID вставляет строку и возвращает её id: LastInsertId у pgx нет.
func InsertID(ctx context.Context, x execer, query string, args ...any) (int64, error) {
	var id int64
	err := x.QueryRowContext(ctx, strings.TrimRight(query, "; \n\t")+" RETURNING id", args...).Scan(&id)
	return id, err
}
