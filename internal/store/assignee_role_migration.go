package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// The row that @assignee grants hang on. No scheme gets one, so nobody's rights change.
func seedAssigneeRole(r pgxRunner) error {
	return r.exec(`INSERT INTO roles(key, name) VALUES (?, 'Issue assignee') ON CONFLICT DO NOTHING`, issue.RoleKeyAssignee)
}

const notAssigneeCheck = `CONSTRAINT project_role_members_not_assignee CHECK (role <> '` + issue.RoleKeyAssignee + `')`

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
