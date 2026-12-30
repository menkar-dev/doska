package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// An administrator's change that moves nobody's rights: the standard scheme step leaves such a scheme alone.
func changeDefaultScheme(t *testing.T, db *sql.DB) {
	t.Helper()
	MustExec(t, db, `INSERT INTO roles(key, name) VALUES ('bystander', 'Bystander')`)
	MustExec(t, db, `INSERT INTO scheme_grants(scheme_id, permission, role) SELECT id, 'browse', 'bystander' FROM permission_schemes WHERE is_default`)
}

// A member by name, one through a group and the grants they stand on.
func seedRightsBefore(t *testing.T, db *sql.DB) []string {
	t.Helper()
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix) VALUES ('alpha', 'Alpha', 1, '2026-01-01T00:00:00.000Z', 'ALP')`)
	MustExec(t, db, `INSERT INTO users(id, username, author, name, created_at) VALUES (71, 'ivy', 'ivy', '', '2026-01-01T00:00:00.000Z'), (72, 'oak', 'oak', '', '2026-01-01T00:00:00.000Z')`)
	MustExec(t, db, `INSERT INTO user_groups(key, name) VALUES ('crew', 'Crew')`)
	MustExec(t, db, `INSERT INTO group_members(group_key, user_id) VALUES ('crew', 72)`)
	MustExec(t, db, `INSERT INTO project_role_members(project, user_id, role) VALUES ('alpha', 71, 'developer')`)
	MustExec(t, db, `INSERT INTO project_role_members(project, group_key, role) VALUES ('alpha', 'crew', 'viewer')`)
	return effectiveRights(t, db)
}

func effectiveRights(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for _, user := range []int64{71, 72} {
		f, found, err := permissionRepo{q: db}.RightsFacts(context.Background(), user)
		Must(t, err)
		if !found {
			t.Fatalf("no user %d", user)
		}
		r := issue.ComputeRights(f)
		for _, p := range issue.Permissions {
			if r.Can(p, "alpha") {
				out = append(out, strconv.FormatInt(user, 10)+"/"+p)
			}
			if r.Own(p, "alpha") {
				out = append(out, strconv.FormatInt(user, 10)+"/own "+p)
			}
		}
	}
	slices.Sort(out)
	return out
}

func checkAssigneeRole(t *testing.T, s *Store, before []string) {
	t.Helper()
	if got := effectiveRights(t, s.DB); !slices.Equal(got, before) || len(got) == 0 {
		t.Errorf("rights: %v, were %v", got, before)
	}
	if got := memberRefsStrings(t, s.DB, grantRows+` WHERE g.role = '@assignee' AND s.name <> 'Limited contributor'`); len(got) != 0 {
		t.Errorf("@assignee grants after the upgrade: %v", got)
	}
	if got := memberRefsStrings(t, s.DB, `SELECT key FROM roles WHERE key = '@assignee'`); len(got) != 1 {
		t.Errorf("the role row: %v", got)
	}
	if _, err := s.DB.Exec(`INSERT INTO project_role_members(project, user_id, role) VALUES ('alpha', 71, '@assignee')`); err == nil {
		t.Error("a member of @assignee was stored")
	}
}
