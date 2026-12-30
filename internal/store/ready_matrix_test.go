package store

import (
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

const matrixStamp = `'2026-01-01T00:00:00.000Z'`

// An invented board of the usual shape: default and own schemes, a custom role, groups, agents, an admin, a disabled user.
func seedMatrixBase(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, p := range []string{"alpha", "beta", "gamma"} {
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix) VALUES (?, ?, 1, `+matrixStamp+`, ?)`, p, p, "P"+strings.ToUpper(p[:2]))
	}
	MustExec(t, db, `UPDATE projects SET archived_at = `+matrixStamp+` WHERE key = 'gamma'`)
	for i, u := range []struct{ name, kind, role string }{
		{"boss", "owner", "member"}, {"ivy", "human", "member"}, {"oak", "human", "member"}, {"ash", "human", "admin"},
		{"elm", "human", "member"}, {"bot-dev", "agent", "member"}, {"bot-qa", "agent", "member"}, {"yew", "human", "member"},
	} {
		MustExec(t, db, `INSERT INTO users(id, username, author, name, kind, role, created_at) VALUES (?, ?, ?, '', ?, ?, `+matrixStamp+`)`,
			70+i, u.name, u.name, u.kind, u.role)
	}
	MustExec(t, db, `UPDATE users SET disabled_at = `+matrixStamp+` WHERE username = 'yew'`)
	MustExec(t, db, `INSERT INTO roles(key, name) VALUES ('tester', 'Tester')`)
	MustExec(t, db, `INSERT INTO permission_schemes(id, name, is_default) VALUES (40, 'Own', ?)`, false)
	for _, g := range [][2]string{{"browse", "tester"}, {"transition", "tester"}, {"browse", "developer"}, {"edit", "@assignee"}, {"browse", "viewer"}} {
		MustExec(t, db, `INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (40, ?, ?)`, g[0], g[1])
	}
	MustExec(t, db, `UPDATE projects SET permission_scheme = 40 WHERE key = 'beta'`)
	MustExec(t, db, `INSERT INTO user_groups(key, name) VALUES ('crew', 'Crew')`)
	MustExec(t, db, `INSERT INTO group_members(group_key, user_id) VALUES ('crew', 72), ('crew', 76)`)
	for _, m := range []struct {
		project string
		user    int
		role    string
	}{{"alpha", 70, "administrator"}, {"alpha", 71, "developer"}, {"alpha", 75, "developer"}, {"beta", 75, "developer"},
		{"beta", 74, "tester"}, {"gamma", 71, "viewer"}, {"alpha", 77, "developer"}} {
		MustExec(t, db, `INSERT INTO project_role_members(project, user_id, role) VALUES (?, ?, ?)`, m.project, m.user, m.role)
	}
	MustExec(t, db, `INSERT INTO project_role_members(project, group_key, role) VALUES ('beta', 'crew', 'viewer'), ('alpha', 'crew', 'viewer')`)
}

func allRights(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for user := int64(70); user < 78; user++ {
		f, found, err := permissionRepo{q: db}.RightsFacts(t.Context(), user)
		Must(t, err)
		if !found {
			t.Fatalf("no user %d", user)
		}
		r := issue.ComputeRights(f)
		for _, project := range []string{"alpha", "beta", "gamma"} {
			for _, p := range issue.Permissions {
				if r.Can(p, project) {
					out = append(out, strconv.FormatInt(user, 10)+"/"+project+"/"+p)
				}
				if r.Own(p, project) {
					out = append(out, strconv.FormatInt(user, 10)+"/"+project+"/own "+p)
				}
			}
		}
	}
	return out
}

// Every row the step may touch.
func rightsRows(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT key || '=' || name FROM roles`,
		grantRows,
		`SELECT project || '/' || COALESCE(group_key, CAST(user_id AS TEXT)) || '/' || role FROM project_role_members`,
		`SELECT key || '/' || COALESCE(CAST(permission_scheme AS TEXT), '-') FROM projects`,
		`SELECT name || '/' || CAST(is_default AS TEXT) FROM permission_schemes`,
		`SELECT author || ': ' || text FROM audit`,
	} {
		rows := memberRefsStrings(t, db, q)
		slices.Sort(rows)
		out = append(out, rows...)
	}
	return out
}

// upgrade brings the seeded base to the current schema; rerun applies the step once more.
func checkReadyUpgrade(t *testing.T, db *sql.DB, upgrade func() *sql.DB, rerun func()) {
	t.Helper()
	seedMatrixBase(t, db)
	changeDefaultScheme(t, db)
	before, members := allRights(t, db), rightsRows(t, db)
	if len(before) < 40 {
		t.Fatalf("too few rights to compare: %v", before)
	}
	db = upgrade()
	if got := allRights(t, db); !slices.Equal(got, before) {
		t.Errorf("rights changed: %v, were %v", got, before)
	}
	after := rightsRows(t, db)
	for _, row := range members {
		if !slices.Contains(after, row) {
			t.Errorf("row lost: %s", row)
		}
	}
	for _, row := range []string{"contributor=Contributor", "administrator=Administrator", "Limited contributor/contributor/take",
		"Limited contributor/@assignee/transition"} {
		if !slices.Contains(after, row) {
			t.Errorf("no %q in %v", row, after)
		}
	}
	if got := memberRefsStrings(t, db, `SELECT role FROM project_role_members WHERE role = 'contributor'`); len(got) != 0 {
		t.Errorf("contributor got members: %v", got)
	}
	rerun()
	if got := rightsRows(t, db); !slices.Equal(got, after) {
		t.Errorf("run again changed: %v, was %v", got, after)
	}
}

// A role key, a role name and a scheme name somebody already uses stay theirs.
func checkReadyTaken(t *testing.T, db *sql.DB, upgrade func() *sql.DB, rerun func()) {
	t.Helper()
	MustExec(t, db, `INSERT INTO roles(key, name) VALUES ('contributor', 'Outsider'), ('helper', 'contributor')`)
	MustExec(t, db, `INSERT INTO permission_schemes(id, name, is_default) VALUES (40, 'limited contributor', ?)`, false)
	MustExec(t, db, `INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (40, 'browse', 'contributor')`)
	db = upgrade()
	after := rightsRows(t, db)
	for _, row := range []string{"contributor=Outsider", "helper=contributor", "limited contributor/contributor/browse",
		"migration: Role contributor and scheme Limited contributor not added, already taken: role key contributor, role name contributor (key helper), scheme name limited contributor"} {
		if !slices.Contains(after, row) {
			t.Errorf("no %q in %v", row, after)
		}
	}
	if slices.Contains(after, "Limited contributor/contributor/take") || slices.Contains(after, "limited contributor/contributor/take") {
		t.Errorf("a taken scheme was written to: %v", after)
	}
	rerun()
	if got := rightsRows(t, db); !slices.Equal(got, after) {
		t.Errorf("run again changed: %v, was %v", got, after)
	}
}

func TestFreshBoardIsTheReadyMatrix(t *testing.T) {
	s := NewTestStore(t)
	got := memberRefsStrings(t, s.DB, `SELECT key || '=' || name FROM roles`)
	for _, want := range []string{"administrator=Project owner", "contributor=Contributor", "developer=Developer", "viewer=Viewer"} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %v", want, got)
		}
	}
}
