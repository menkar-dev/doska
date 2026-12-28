package store

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// The row that @assignee grants hang on. No scheme gets one, so nobody's rights change.
func seedAssigneeRole(r migRunner) error {
	return r.exec(`INSERT INTO roles(key, name) VALUES (?, 'Issue assignee') ON CONFLICT DO NOTHING`, issue.RoleKeyAssignee)
}

const notAssigneeCheck = `CONSTRAINT project_role_members_not_assignee CHECK (role <> '` + issue.RoleKeyAssignee + `')`

// SQLite adds no constraint to a table: rebuild it.
func migrateAssigneeRoleSQLite(ctx context.Context, tx *sql.Tx) error {
	var done int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'project_role_members'
		AND sql LIKE '%project_role_members_not_assignee%'`).Scan(&done); err != nil || done > 0 {
		return err
	}
	if err := seedAssigneeRole(sqlRunner{ctx, tx}); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		CREATE TABLE project_role_members_new (
			project   TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
			user_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
			group_key TEXT REFERENCES user_groups(key) ON DELETE CASCADE,
			role      TEXT NOT NULL REFERENCES roles(key),
			CHECK ((user_id IS NULL) <> (group_key IS NULL)),
			`+notAssigneeCheck+`
		);
		INSERT INTO project_role_members_new(project, user_id, group_key, role)
			SELECT project, user_id, group_key, role FROM project_role_members;
		DROP TABLE project_role_members;
		ALTER TABLE project_role_members_new RENAME TO project_role_members;`+memberRefsIndexes)
	return err
}

func migrateAssigneeRolePG(ctx context.Context, tx pgx.Tx) error {
	r := pgxRunner{ctx, tx}
	if err := seedAssigneeRole(r); err != nil {
		return err
	}
	done, err := r.rows(`SELECT 1 FROM pg_constraint WHERE conrelid = 'project_role_members'::regclass
		AND conname = 'project_role_members_not_assignee'`)
	if err != nil || len(done) > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `ALTER TABLE project_role_members ADD `+notAssigneeCheck)
	return err
}
