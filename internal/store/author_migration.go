package store

import (
	"context"
	"strings"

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

// A board created just now: the role Reporter, and what the standard table adds to the ready matrix.
func addStandardRights(r pgxRunner) error {
	if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, ?)`, issue.RoleKeyReporter, reporterRoleName); err != nil {
		return err
	}
	for _, g := range grantList(standardGrants()) {
		role, perm, _ := strings.Cut(g, "/")
		if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role)
			SELECT id, ?, ? FROM permission_schemes WHERE is_default ON CONFLICT DO NOTHING`, perm, role); err != nil {
			return err
		}
	}
	return nil
}
