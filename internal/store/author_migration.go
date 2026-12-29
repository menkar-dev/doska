package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// The row that @author grants hang on, and the author of every issue: the account that signed its first journal entry.
// No scheme gets a grant here, so an existing board keeps its rights.
func migrateAuthorLinkPG(ctx context.Context, tx pgx.Tx) error {
	r := pgxRunner{ctx, tx}
	if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, 'Issue author') ON CONFLICT DO NOTHING`, issue.RoleKeyAuthor); err != nil {
		return err
	}
	have, err := r.rows(`SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
		AND table_name = 'tasks' AND column_name = 'author_id'`)
	if err != nil || len(have) > 0 {
		return err
	}
	ddl, err := pgSchemaFS.ReadFile("schema_pg_025_author.sql")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, string(ddl))
	return err
}

var reporterPerms = []string{issue.PermBrowse, issue.PermCreate, issue.PermComment}

// A board created just now: the author edits their issue, and the role Reporter files issues and edits only those.
func addAuthorRights(r pgxRunner) error {
	if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, 'Reporter')`, issue.RoleKeyReporter); err != nil {
		return err
	}
	for _, p := range reporterPerms {
		if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role)
			SELECT id, ?, ? FROM permission_schemes WHERE is_default`, p, issue.RoleKeyReporter); err != nil {
			return err
		}
	}
	return r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role)
		SELECT id, ?, ? FROM permission_schemes WHERE is_default ON CONFLICT DO NOTHING`, issue.PermEdit, issue.RoleKeyAuthor)
}
