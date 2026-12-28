package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// What edit allowed before the split into its own rights.
var splitFromEdit = []string{issue.PermAssign, issue.PermTake, issue.PermPlan}

const permissionCheck = `CHECK (permission IN ('browse', 'create', 'edit', 'assign', 'take', 'plan', 'transition',
	'comment', 'delete', 'manage_sprints', 'administer'))`

// seededGrants are the grants of a fresh board after every migration.
func seededGrants() map[string][]string {
	out := map[string][]string{}
	for role, perms := range seedRoleGrants {
		out[role] = slices.Clone(perms)
		if slices.Contains(perms, issue.PermEdit) {
			out[role] = append(out[role], splitFromEdit...)
		}
	}
	return out
}

// Every role with edit gets the three rights, so nobody's effective rights change.
func grantSplitRights(r migRunner, stamp string) error {
	rows, err := r.rows(`SELECT s.name, g.role FROM scheme_grants g JOIN permission_schemes s ON s.id = g.scheme_id
		WHERE g.permission = 'edit'`)
	if err != nil {
		return err
	}
	for _, p := range splitFromEdit {
		if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role)
			SELECT scheme_id, ?, role FROM scheme_grants WHERE permission = 'edit'`, p); err != nil {
			return err
		}
	}
	// a fresh board has nothing to tell its administrator
	used, err := r.rows(`SELECT 1 WHERE EXISTS (SELECT 1 FROM projects) OR EXISTS (SELECT 1 FROM users WHERE kind <> 'owner')`)
	if err != nil || len(used) == 0 || len(rows) == 0 {
		return err
	}
	list := make([]string, len(rows))
	for i, x := range rows {
		list[i] = migStr(x[0]) + "/" + migStr(x[1])
	}
	slices.Sort(list)
	text := fmt.Sprintf("Rights assign, take and plan added to every role that had edit: %s", strings.Join(list, ", "))
	return r.exec(`INSERT INTO audit(at, author, subject, text) VALUES (?, 'migration', 'permissions', ?)`, stamp, text)
}

func migrateSplitRightsSQLite(ctx context.Context, tx *sql.Tx) error {
	var done int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'scheme_grants' AND sql LIKE '%''plan''%'`).Scan(&done); err != nil || done > 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE scheme_grants_new (
			scheme_id  INTEGER NOT NULL REFERENCES permission_schemes(id) ON DELETE CASCADE,
			permission TEXT NOT NULL `+permissionCheck+`,
			role       TEXT NOT NULL REFERENCES roles(key),
			PRIMARY KEY (scheme_id, permission, role)
		);
		INSERT INTO scheme_grants_new(scheme_id, permission, role) SELECT scheme_id, permission, role FROM scheme_grants;
		DROP TABLE scheme_grants;
		ALTER TABLE scheme_grants_new RENAME TO scheme_grants;
		CREATE INDEX scheme_grants_role ON scheme_grants(role);`); err != nil {
		return err
	}
	return grantSplitRights(sqlRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
}

func migrateSplitRightsPG(ctx context.Context, tx pgx.Tx) error {
	r := pgxRunner{ctx, tx}
	done, err := r.rows(`SELECT 1 FROM pg_constraint WHERE conrelid = 'scheme_grants'::regclass AND contype = 'c'
		AND pg_get_constraintdef(oid) LIKE '%''plan''%'`)
	if err != nil || len(done) > 0 {
		return err
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE scheme_grants DROP CONSTRAINT scheme_grants_permission_check;
		ALTER TABLE scheme_grants ADD CONSTRAINT scheme_grants_permission_check `+permissionCheck); err != nil {
		return err
	}
	return grantSplitRights(r, time.Now().UTC().Format(TimeLayout))
}
