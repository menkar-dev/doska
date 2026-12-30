package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

const (
	fieldUsage   = "usage_statistics"
	usageSubject = "usage"
)

type usageCfg struct {
	Enabled bool `json:"enabled"`
}

type usageRepo struct {
	s *Store
	q *sql.DB
}

var _ issue.UsageRepo = usageRepo{}

func (s *Store) UsageRepo() issue.UsageRepo { return usageRepo{s, s.DB} }

func (r usageRepo) UsageEnabled(ctx context.Context) (bool, error) {
	var raw string
	err := r.q.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldUsage).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var c usageCfg
	err = json.Unmarshal([]byte(raw), &c)
	return c.Enabled, err
}

func (r usageRepo) SetUsageEnabled(ctx context.Context, on bool, author string) error {
	cfg, err := json.Marshal(usageCfg{on})
	if err != nil {
		return err
	}
	ev := issue.Ev("au.usage_off")
	if on {
		ev = issue.Ev("au.usage_on")
	}
	return r.s.Write(ctx, func(tx Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO fields(key, name, type, config) VALUES (?, 'Usage statistics', 'settings', ?)
			ON CONFLICT (key) DO UPDATE SET config = excluded.config`, fieldUsage, string(cfg)); err != nil {
			return err
		}
		return r.s.auditTx(tx).Audit(ctx, author, usageSubject, ev)
	})
}

type usageRowJSON struct {
	Day      string `json:"day"`
	Name     string `json:"name"`
	Audience string `json:"audience"`
	N        int64  `json:"n"`
}

// The rows travel as one JSON value, so that the statement stays a constant.
func (r usageRepo) AddUsage(ctx context.Context, rows []issue.UsageRow) error {
	if len(rows) == 0 {
		return nil
	}
	list := make([]usageRowJSON, len(rows))
	for i, x := range rows {
		list[i] = usageRowJSON{x.Day, x.Name, string(x.Audience), x.N}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = r.q.ExecContext(ctx, `INSERT INTO usage_counters(day, name, audience, n)
		SELECT day, name, audience, n FROM jsonb_to_recordset(CAST(? AS jsonb)) AS x(day date, name text, audience text, n bigint)
		ON CONFLICT (day, name, audience) DO UPDATE SET n = usage_counters.n + excluded.n`, string(b))
	return err
}

func (r usageRepo) UsageTotals(ctx context.Context, weekFrom, monthFrom string) ([]issue.UsageTotal, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT name, audience, COALESCE(SUM(n) FILTER (WHERE day >= ?), 0), SUM(n)
		FROM usage_counters WHERE day >= ? GROUP BY name, audience`, weekFrom, monthFrom)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.UsageTotal
	for rows.Next() {
		var x issue.UsageTotal
		if err := rows.Scan(&x.Name, &x.Audience, &x.Week, &x.Month); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r usageRepo) DeleteUsageBefore(ctx context.Context, day string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM usage_counters WHERE day < ?`, day)
	return err
}

func (r usageRepo) DeleteUsage(ctx context.Context, author string) error {
	return r.s.Write(ctx, func(tx Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM usage_counters`); err != nil {
			return err
		}
		return r.s.auditTx(tx).Audit(ctx, author, usageSubject, issue.Ev("au.usage_deleted"))
	})
}
