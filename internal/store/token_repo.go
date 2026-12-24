package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

// Личные API-токены и учёт общего токена: строки api_tokens и legacy_token_usage. Секрета здесь нет вовсе,
// хэш отдаёт только TokenByPrefix.

type tokenRepo struct{ q Querier }

type tokenTx struct {
	tokenRepo
	tx *sql.Tx
}

var (
	_ issue.TokenRepo = tokenRepo{}
	_ issue.TokenTx   = tokenTx{}
)

// TokenRepo — чтения токенов для сервисного слоя.
func (s *Store) TokenRepo() issue.TokenRepo { return tokenRepo{s.DB} }

const tokenCols = `id, user_id, name, prefix, created_at, last_used_at, expires_at, revoked_at`

func scanToken(r rowScanner, extra ...any) (*issue.APIToken, error) {
	t := &issue.APIToken{}
	var last, exp, rev sql.NullString
	err := r.Scan(append([]any{&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.CreatedAt, &last, &exp, &rev}, extra...)...)
	t.LastUsedAt, t.ExpiresAt, t.RevokedAt = last.String, exp.String, rev.String
	return t, err
}

func (r tokenRepo) TokenByPrefix(ctx context.Context, prefix string) (*issue.APIToken, string, bool, error) {
	var hash string
	t, err := scanToken(r.q.QueryRowContext(ctx, `SELECT `+tokenCols+`, hash FROM api_tokens WHERE prefix = ?`, prefix), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	return t, hash, err == nil, err
}

func (r tokenRepo) TokenByID(ctx context.Context, id int64) (*issue.APIToken, bool, error) {
	t, err := scanToken(r.q.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return t, err == nil, err
}

func (r tokenRepo) Tokens(ctx context.Context, userID int64) ([]*issue.APIToken, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.APIToken
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r tokenRepo) LegacyUsage(ctx context.Context) ([]*issue.LegacyUse, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT author, requests, first_at, last_at FROM legacy_token_usage ORDER BY last_at DESC, author`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.LegacyUse
	for rows.Next() {
		u := &issue.LegacyUse{}
		if err := rows.Scan(&u.Author, &u.Requests, &u.FirstSeen, &u.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r tokenTx) InsertToken(ctx context.Context, t issue.APIToken, hash string) (int64, error) {
	var exp any
	if t.ExpiresAt != "" {
		exp = t.ExpiresAt
	}
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO api_tokens(user_id, name, prefix, hash, created_at, expires_at) VALUES (?,?,?,?,?,?) RETURNING id`,
		t.UserID, t.Name, t.Prefix, hash, t.CreatedAt, exp).Scan(&id)
	return id, err
}

func (r tokenTx) RevokeToken(ctx context.Context, id int64, at string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, at, id)
	return err
}

func (r tokenTx) RevokeUserTokens(ctx context.Context, userID int64, at string) (int64, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, at, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r tokenTx) TouchToken(ctx context.Context, id int64, at string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, at, id)
	return err
}

func (r tokenTx) PruneLegacyUsage(ctx context.Context, before string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM legacy_token_usage WHERE last_at < ?`, before)
	return err
}

func (r tokenTx) AddLegacyUsage(ctx context.Context, author string, n int64, first, last string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO legacy_token_usage(author, requests, first_at, last_at) VALUES (?,?,?,?)
		ON CONFLICT (author) DO UPDATE SET requests = legacy_token_usage.requests + excluded.requests,
			last_at = CASE WHEN excluded.last_at > legacy_token_usage.last_at THEN excluded.last_at ELSE legacy_token_usage.last_at END`,
		author, n, first, last)
	return err
}
