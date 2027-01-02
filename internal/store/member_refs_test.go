package store

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

func memberRefsStrings(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	out, err := StringList(context.Background(), db, q)
	Must(t, err)
	slices.Sort(out)
	return out
}

// A role is held by one user or one group that exists, once in a project, and goes away with its holder.
func TestRoleMembersFollowUsersAndGroups(t *testing.T) {
	s := NewTestStore(t)
	seedRightsBefore(t, s.DB)
	const add = `INSERT INTO project_role_members(project, user_id, group_key, role) VALUES (`
	for name, values := range map[string]string{
		"no such user":    `'alpha', 99, NULL`,
		"no such group":   `'alpha', NULL, 'ghosts'`,
		"both":            `'alpha', 72, 'crew'`,
		"neither":         `'alpha', NULL, NULL`,
		"second role":     `'alpha', 71, NULL`,
		"group, second":   `'alpha', NULL, 'crew'`,
		"no such project": `'nope', 72, NULL`,
	} {
		if _, err := s.DB.Exec(add + values + `, 'viewer')`); err == nil {
			t.Errorf("%s: the row was stored", name)
		}
	}
	MustExec(t, s.DB, add+`'alpha', 72, NULL, 'viewer')`)
	MustExec(t, s.DB, `DELETE FROM users WHERE id = 71`)
	MustExec(t, s.DB, `DELETE FROM user_groups WHERE key = 'crew'`)
	if got := memberRefsStrings(t, s.DB, `SELECT COALESCE(group_key, CAST(user_id AS TEXT)) FROM project_role_members WHERE project = 'alpha'`); !slices.Equal(got, []string{"72"}) {
		t.Errorf("left after the user and the group are deleted: %v", got)
	}
}
