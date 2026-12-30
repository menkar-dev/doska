package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

const fieldSecondStep = "second_step_admins"

type secondStepCfg struct {
	Required bool `json:"required"`
}

type secondStepRepo struct{ q Querier }

type secondStepTx struct {
	secondStepRepo
	tx *sql.Tx
}

var (
	_ issue.SecondStepRepo = secondStepRepo{}
	_ issue.SecondStepTx   = secondStepTx{}
)

func (s *Store) SecondStepRepo() issue.SecondStepRepo { return secondStepRepo{s.DB} }

const secondStepCols = `user_id, secret, enabled_at IS NOT NULL, last_step, paused_until`

func scanSecondStep(r rowScanner) (issue.SecondStep, error) {
	var s issue.SecondStep
	var paused sql.NullString
	err := r.Scan(&s.UserID, &s.Secret, &s.Enabled, &s.LastStep, &paused)
	if err == nil && paused.Valid {
		s.PausedUntil, err = time.Parse(TimeLayout, paused.String)
	}
	return s, err
}

func oneSecondStep(row *sql.Row) (issue.SecondStep, bool, error) {
	s, err := scanSecondStep(row)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

func (r secondStepRepo) SecondStepOf(ctx context.Context, userID int64) (issue.SecondStep, bool, error) {
	return oneSecondStep(r.q.QueryRowContext(ctx, `SELECT `+secondStepCols+` FROM second_steps WHERE user_id = ?`, userID))
}

func (r secondStepTx) LockSecondStep(ctx context.Context, userID int64) (issue.SecondStep, bool, error) {
	return oneSecondStep(r.tx.QueryRowContext(ctx, `SELECT `+secondStepCols+` FROM second_steps WHERE user_id = ? FOR UPDATE`, userID))
}

func (r secondStepTx) CountWrongCode(ctx context.Context, userID int64) (int, error) {
	var n int
	err := r.tx.QueryRowContext(ctx, `UPDATE second_steps SET wrong_codes = wrong_codes + 1 WHERE user_id = ? RETURNING wrong_codes`, userID).Scan(&n)
	return n, err
}

func (r secondStepTx) PauseCodes(ctx context.Context, userID int64, until time.Time) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE second_steps SET paused_until = ? WHERE user_id = ?`, until.UTC().Format(TimeLayout), userID)
	return err
}

func (r secondStepTx) ForgetWrongCodes(ctx context.Context, userID int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE second_steps SET wrong_codes = 0, paused_until = NULL WHERE user_id = ?`, userID)
	return err
}

func (r secondStepRepo) RecoveryCodesLeft(ctx context.Context, userID int64) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

func (r secondStepRepo) EnabledSecondSteps(ctx context.Context) ([]issue.SecondStep, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+secondStepCols+` FROM second_steps WHERE enabled_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.SecondStep
	for rows.Next() {
		x, err := scanSecondStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r secondStepRepo) AdminsNeedSecondStep(ctx context.Context) (bool, error) {
	var raw string
	err := r.q.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldSecondStep).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var c secondStepCfg
	err = json.Unmarshal([]byte(raw), &c)
	return c.Required, err
}

func (r secondStepTx) PutPendingSecret(ctx context.Context, userID int64, sealed string) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `INSERT INTO second_steps(user_id, secret) VALUES (?,?)
		ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret WHERE second_steps.enabled_at IS NULL`, userID, sealed)
	return oneRow(res, err)
}

func (r secondStepTx) EnableSecondStep(ctx context.Context, userID int64, sealed string, step int64) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE second_steps SET enabled_at = now(), last_step = ?
		WHERE user_id = ? AND secret = ? AND enabled_at IS NULL`, step, userID, sealed)
	return oneRow(res, err)
}

func (r secondStepTx) UseStep(ctx context.Context, userID, step int64) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE second_steps SET last_step = ?
		WHERE user_id = ? AND enabled_at IS NOT NULL AND last_step < ?`, step, userID, step)
	return oneRow(res, err)
}

func (r secondStepTx) UseRecoveryCode(ctx context.Context, userID int64, hash string) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE recovery_codes SET used_at = now()
		WHERE user_id = ? AND hash = ? AND used_at IS NULL`, userID, hash)
	return oneRow(res, err)
}

func (r secondStepTx) ReplaceRecoveryCodes(ctx context.Context, userID int64, hashes []string) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO recovery_codes(user_id, hash) VALUES (?,?)`, userID, h); err != nil {
			return err
		}
	}
	return nil
}

func (r secondStepTx) DropSecondStep(ctx context.Context, userID int64) (bool, error) {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return false, err
	}
	res, err := r.tx.ExecContext(ctx, `DELETE FROM second_steps WHERE user_id = ? AND enabled_at IS NOT NULL`, userID)
	return oneRow(res, err)
}

func (r secondStepTx) SetAdminsNeedSecondStep(ctx context.Context, on bool) error {
	cfg, err := json.Marshal(secondStepCfg{on})
	if err != nil {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO fields(key, name, type, config) VALUES (?, 'Second step', 'settings', ?)
		ON CONFLICT (key) DO UPDATE SET config = excluded.config`, fieldSecondStep, string(cfg))
	return err
}
