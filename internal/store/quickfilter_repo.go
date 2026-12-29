package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// Одна строка fields, как у настроек доски: схема баз не меняется.
const fieldQuickFilters = "ui_quick"

type quickRepo struct{ filterRepo }

type quickTx struct {
	quickRepo
	tx *sql.Tx
}

var (
	_ issue.QuickRepo = quickRepo{}
	_ issue.QuickTx   = quickTx{}
)

func (s *Store) QuickRepo() issue.QuickRepo {
	return quickRepo{filterRepo{q: s.DB, dialect: s.Dialect, now: func() time.Time { return s.Now() }}}
}

func (r quickRepo) QuickBook(ctx context.Context) (*issue.QuickBook, error) {
	b := &issue.QuickBook{}
	var raw string
	err := r.q.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldQuickFilters).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), b); err != nil {
		return nil, fmt.Errorf("fields.config of %s: %w", fieldQuickFilters, err)
	}
	return b, nil
}

func (r quickRepo) VisibleQuick(ctx context.Context, fs []*issue.QuickFilter) ([]*issue.QuickFilter, error) {
	if issue.SeesAll(ctx) || len(fs) == 0 {
		return fs, nil
	}
	byID, list := map[int64]*issue.QuickFilter{}, make([]*issue.SavedFilter, len(fs))
	for i, f := range fs {
		byID[f.ID], list[i] = f, &issue.SavedFilter{ID: f.ID, JQL: f.JQL}
	}
	// проект фильтра проекта назван самой доской
	seen, err := r.narrow(ctx, list, func(s *issue.SavedFilter) bool { return byID[s.ID].Project != "" })
	if err != nil {
		return nil, err
	}
	out := make([]*issue.QuickFilter, 0, len(seen))
	for _, s := range seen {
		c := *byID[s.ID]
		c.JQL = s.JQL
		out = append(out, &c)
	}
	return out, nil
}

func (r quickTx) PutQuickBook(ctx context.Context, b *issue.QuickBook) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO fields(key, name, type, config) VALUES (?, 'Quick filters', 'settings', ?)
		ON CONFLICT (key) DO UPDATE SET config = excluded.config`, fieldQuickFilters, string(raw))
	return err
}

func (r quickTx) Sorts(ctx context.Context, jql string) (bool, error) {
	q, err := CompileJQL(ctx, r.q, r.dialect, jql, r.now())
	if err != nil {
		return false, err
	}
	return q.Order != "", nil
}
