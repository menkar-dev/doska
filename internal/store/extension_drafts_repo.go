package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// ExtensionDrafts keeps versions that nobody has installed yet.
type ExtensionDrafts struct{ s *Store }

func (s *Store) ExtensionDrafts() ExtensionDrafts { return ExtensionDrafts{s} }

// Drafts are extensions with no version in use, each with what its newest version says.
func (d ExtensionDrafts) Drafts(ctx context.Context) ([]*issue.ExtensionRow, error) {
	rows, err := d.s.DB.QueryContext(ctx, `SELECT e.id, v.name, v.version, v.author, v.description FROM extensions e
		JOIN extension_versions v ON v.seq = (SELECT MAX(x.seq) FROM extension_versions x WHERE x.extension = e.id)
		WHERE e.current = 0 ORDER BY e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.ExtensionRow
	for rows.Next() {
		e := &issue.ExtensionRow{}
		if err := rows.Scan(&e.ID, &e.Name, &e.Version, &e.Author, &e.Description); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveVersion adds a version next to the one in use, with its line in the audit.
func (d ExtensionDrafts) SaveVersion(ctx context.Context, v issue.ExtensionVersion, subject string, ev i18n.M) (seq int64, err error) {
	err = d.s.Write(ctx, func(tx Tx) error {
		t := extensionTx{newTaskUnit(d.s, tx)}
		if seq, err = t.saveVersion(ctx, v); err != nil {
			return err
		}
		return t.Audit(ctx, v.InstalledBy, subject, ev)
	})
	return seq, err
}
