package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

const (
	auditSelect = `SELECT id, at, author, subject, text, key, args FROM audit WHERE (? = 0 OR id `
	auditDesc   = auditSelect + `< ?) ORDER BY id DESC LIMIT ?`
	auditAsc    = auditSelect + `> ?) ORDER BY id ASC LIMIT ?`
)

// auditRepo — чтения журнала настроек: запросы и сборка модели, правил нет. Текст записи собирается на языке
// читателя из ключа и аргументов.
type auditRepo struct {
	q      Querier
	render func(context.Context) *evRender
}

// auditTx — запись журнала в транзакции единицы работы; журнал пишет только он.
type auditTx struct {
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.AuditRepo = auditRepo{}
	_ issue.AuditTx   = auditTx{}
)

// AuditRepo — чтения журнала настроек для сервисного слоя.
func (s *Store) AuditRepo() issue.AuditRepo { return auditRepo{s.DB, s.renderer} }

// auditTx — запись журнала над транзакцией; единицы работы доменов раздают её своим методом Audit.
func (s *Store) auditTx(tx *sql.Tx) auditTx { return auditTx{tx, s.Stamp} }

func (r auditRepo) AuditCount(ctx context.Context) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`).Scan(&n)
	return n, err
}

func (r auditRepo) AuditEntries(ctx context.Context, after int64, asc bool, limit int) ([]issue.AuditEntry, error) {
	rd := r.render(ctx)
	var rows *sql.Rows
	var err error
	if asc {
		rows, err = r.q.QueryContext(ctx, auditAsc, after, after, limit)
	} else {
		rows, err = r.q.QueryContext(ctx, auditDesc, after, after, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []issue.AuditEntry{}
	for rows.Next() {
		var e issue.AuditEntry
		var key, args sql.NullString
		if err := rows.Scan(&e.ID, &e.At, &e.Author, &e.Subject, &e.Text, &key, &args); err != nil {
			return nil, err
		}
		e.Text = rd.text(key.String, args.String, e.Text)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Audit пишет запись: ключ и аргументы, а в text — запасной текст на языке по умолчанию.
func (w auditTx) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	_, err := w.tx.ExecContext(ctx, `INSERT INTO audit(at, author, subject, text, key, args) VALUES (?,?,?,?,?,?)`,
		w.stamp(), authorOr(author), subject, evPlain(e), e.Key, marshalArgs(ctx, w.tx, e.Args))
	return err
}
