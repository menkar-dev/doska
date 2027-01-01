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

// The text of a record is rendered in the reader's language from key and arguments.
type auditRepo struct {
	q      Querier
	render func(context.Context) *evRender
}

type auditTx struct {
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.AuditRepo = auditRepo{}
	_ issue.AuditTx   = auditTx{}
)

func (s *Store) AuditRepo() issue.AuditRepo { return auditRepo{s.DB, s.renderer} }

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

// Audit stores key and arguments, and text in the default language as a fallback.
func (w auditTx) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	_, err := w.tx.ExecContext(ctx, `INSERT INTO audit(at, author, subject, text, key, args) VALUES (?,?,?,?,?,?)`,
		w.stamp(), authorOr(author), subject, evPlain(e), e.Key, marshalArgs(ctx, w.tx, e.Args))
	return err
}
