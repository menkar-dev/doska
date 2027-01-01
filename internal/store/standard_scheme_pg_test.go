package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The standard scheme, written out.
func standardRows() []string {
	var out []string
	for role, perms := range map[string]string{
		"administrator": "browse create edit assign take plan transition comment delete manage_sprints administer",
		"developer":     "browse create edit transition comment take assign plan",
		"contributor":   "browse create comment take",
		"reporter":      "browse create comment",
		"viewer":        "browse",
		"@assignee":     "edit transition comment take",
		"@author":       "edit transition comment take",
	} {
		for _, p := range strings.Fields(perms) {
			out = append(out, "Default/"+role+"/"+p)
		}
	}
	slices.Sort(out)
	return out
}

// The default scheme of a fresh 0.9.0 board.
func release090Rows() []string {
	var out []string
	for _, row := range standardRows() {
		role, perm, _ := strings.Cut(strings.TrimPrefix(row, "Default/"), "/")
		if role == "reporter" || role == "@author" || role == "@assignee" && (perm == "comment" || perm == "take") {
			continue
		}
		out = append(out, row)
	}
	return out
}

const (
	defaultRows = grantRows + ` WHERE s.name = 'Default' ORDER BY 1`
	otherRows   = grantRows + ` WHERE s.name <> 'Default' ORDER BY 1`
	roleRows    = `SELECT key || '=' || name FROM roles ORDER BY 1`
	noticeRows  = `SELECT text FROM audit WHERE author = 'migration' AND subject = 'permissions' ORDER BY id`
)

func TestPgMigrationStandardScheme(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	// 0.9.0 ended with this file; older boards had not reached the ready matrix
	release := slices.Index(all, "schema_pg_024_git_servers.sql") + 1
	older := slices.Index(all, pgGoStep+"ready-matrix")
	const project = `INSERT INTO projects(key, name, workflow_id, created_at, prefix, permission_scheme)
		SELECT 'alpha', 'Alpha', 1, '2026-01-01T00:00:00.000Z', 'ALP', id FROM permission_schemes WHERE is_default`
	grant := func(scheme, role, perm string) string {
		return `INSERT INTO scheme_grants(scheme_id, permission, role) SELECT id, '` + perm + `', '` + role + `' FROM permission_schemes WHERE name = '` + scheme + `'`
	}
	// the owner's board: issue rights moved to @assignee and @author, Reporter made, Contributor empty
	ownersBoard := []string{
		`INSERT INTO roles(key, name) VALUES ('reporter', 'Reporter')`,
		grant("Default", "reporter", "browse"), grant("Default", "reporter", "create"), grant("Default", "reporter", "comment"),
	}
	for _, role := range []string{"@assignee", "@author"} {
		for _, p := range []string{"edit", "transition", "comment", "take"} {
			if role == "@assignee" && (p == "edit" || p == "transition") {
				continue
			}
			ownersBoard = append(ownersBoard, grant("Default", role, p))
		}
	}
	emptied := `DELETE FROM scheme_grants WHERE role = 'contributor' AND scheme_id IN (SELECT id FROM permission_schemes WHERE is_default)`
	member := `WITH u AS (INSERT INTO users(username, author, name, created_at) VALUES ('ivy', 'ivy', '', '2026-01-01T00:00:00.000Z') RETURNING id)
		INSERT INTO project_role_members(project, user_id, role) SELECT 'alpha', id, 'contributor' FROM u`
	brought := func(skip ...string) []string {
		return slices.DeleteFunc(standardRows(), func(r string) bool { return slices.Contains(skip, strings.Split(r, "/")[1]) })
	}
	for _, c := range []struct {
		name    string
		from    int
		before  []string
		late    bool     // apply before just ahead of the step
		want    []string // nil: the default scheme stays as it was
		role    string   // the reporter row after, "" for none
		journal []string
		filled  bool   // the empty Contributor got its four rights
		silent  string // no journal line about it
	}{
		{name: "0.9.0", from: release, want: brought(), role: "reporter=Reporter",
			journal: []string{"Added role reporter", "brought to the standard one"}},
		{name: "older seed", from: older, want: brought(), role: "reporter=Reporter",
			journal: []string{"Added role reporter", "brought to the standard one"}},
		{name: "changed", from: release, before: []string{grant("Default", "developer", "delete")}, role: "reporter=Reporter",
			journal: []string{"Added role reporter", "not brought to the standard one"}},
		{name: "right removed", from: older, before: []string{`DELETE FROM scheme_grants WHERE role = 'developer' AND permission = 'comment'`},
			filled: true, role: "reporter=Reporter", journal: []string{"not brought to the standard one"}},
		{name: "scheme of a project", from: release, before: []string{
			`INSERT INTO permission_schemes(name, is_default) VALUES ('Own', false)`,
			`INSERT INTO scheme_grants(scheme_id, permission, role) SELECT o.id, g.permission, g.role FROM scheme_grants g, permission_schemes o WHERE o.name = 'Own'`,
			`UPDATE projects SET permission_scheme = (SELECT id FROM permission_schemes WHERE name = 'Own')`,
		}, want: brought(), role: "reporter=Reporter", journal: []string{"brought to the standard one"}},
		{name: "own reporter role", from: release, before: []string{
			`INSERT INTO roles(key, name) VALUES ('reporter', 'Press')`,
			`INSERT INTO permission_schemes(name, is_default) VALUES ('Own', false)`,
			grant("Own", "reporter", "delete"),
		}, want: brought("reporter"), role: "reporter=Press", journal: []string{"already there", "brought to the standard one"}},
		{name: "reporter without rights", from: release, before: []string{`INSERT INTO roles(key, name) VALUES ('reporter', 'Reporter')`},
			want: brought("reporter"), role: "reporter=Reporter", journal: []string{"already there"}},
		{name: "reporter in the default", from: release, before: []string{
			`INSERT INTO roles(key, name) VALUES ('reporter', 'Press')`, grant("Default", "reporter", "browse"),
		}, role: "reporter=Press", journal: []string{"already there", "not brought to the standard one"}},
		{name: "name taken", from: release, before: []string{`INSERT INTO roles(key, name) VALUES ('press', 'reporter')`},
			want: brought("reporter"), journal: []string{"name is already taken", "brought to the standard one"}},
		{name: "own contributor role", from: older, before: []string{`INSERT INTO roles(key, name) VALUES ('contributor', 'Partner')`},
			want: brought("contributor"), role: "reporter=Reporter", journal: []string{"Rights of the role contributor", "brought to the standard one"}},
		{name: "older seed, contributor with a member", from: older, late: true, before: []string{member},
			want: brought("contributor"), role: "reporter=Reporter", journal: []string{"has members and no rights", "brought to the standard one"}},
		{name: "contributor renamed", from: release, before: []string{`UPDATE roles SET name = 'Partner' WHERE key = 'contributor'`},
			want: brought(), role: "reporter=Reporter", journal: []string{"brought to the standard one"}, silent: "contributor"},
		{name: "limited chosen as default", from: older, late: true, before: []string{
			`UPDATE permission_schemes SET is_default = (name = 'Limited contributor')`,
		}, role: "reporter=Reporter", journal: []string{"not brought to the standard one"}},
		{name: "the owner's board", from: older, late: true, before: ownersBoard, filled: true, role: "reporter=Reporter",
			journal: []string{"not brought to the standard one", "had no members and no rights"}},
		{name: "changed, contributor emptied", from: release, before: []string{emptied, grant("Default", "developer", "delete")},
			filled: true, role: "reporter=Reporter", journal: []string{"had no members and no rights"}},
		{name: "changed, contributor with a member", from: release, before: []string{emptied, grant("Default", "developer", "delete"), member},
			role: "reporter=Reporter", journal: []string{"has members and no rights"}},
		{name: "changed, contributor with one right", from: release, before: []string{emptied, grant("Default", "contributor", "browse")},
			role: "reporter=Reporter", journal: []string{"has its own rights"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dbName := PgRandName("tb_std_")
			_, err := admin.ExecContext(ctx, `CREATE DATABASE `+dbName)
			Must(t, err)
			t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+dbName+` WITH (FORCE)`) })
			url := PgDBURL(raw, dbName)
			at := slices.Index(all, pgGoStep+"standard-scheme")
			migrate := func(upTo int) {
				t.Helper()
				PgMigrations = slices.Clone(all[:upTo])
				err := MigratePG(ctx, url)
				PgMigrations = all
				Must(t, err)
			}
			migrate(c.from)
			db, err := openPGDB(url)
			Must(t, err)
			defer db.Close()
			MustExec(t, db, project)
			if c.late {
				migrate(at)
			}
			for _, q := range c.before {
				MustExec(t, db, q)
			}
			if c.name == "0.9.0" {
				if got := memberRefsStrings(t, db, defaultRows); !slices.Equal(got, release090Rows()) {
					t.Fatalf("not a 0.9.0 board: %v", got)
				}
			}
			migrate(at)
			defaults := memberRefsStrings(t, db, defaultRows)
			others := memberRefsStrings(t, db, otherRows)
			roles := memberRefsStrings(t, db, roleRows)
			notices := len(memberRefsStrings(t, db, noticeRows))

			// a start interrupted inside the step leaves nothing behind
			interrupted(t, url)
			if got := memberRefsStrings(t, db, defaultRows); !slices.Equal(got, defaults) || len(memberRefsStrings(t, db, noticeRows)) != notices {
				t.Fatalf("after the interrupted start: %v", got)
			}
			check := func() {
				t.Helper()
				want := c.want
				if want == nil {
					want = slices.Clone(defaults)
					if c.filled {
						for _, p := range []string{"browse", "create", "comment", "take"} {
							want = append(want, "Default/contributor/"+p)
						}
						slices.Sort(want)
					}
				}
				if got := memberRefsStrings(t, db, defaultRows); !slices.Equal(got, want) {
					t.Errorf("default: %v, want %v", got, want)
				}
				if got := memberRefsStrings(t, db, otherRows); !slices.Equal(got, others) {
					t.Errorf("other schemes: %v, were %v", got, others)
				}
				var reporter []string
				for _, r := range memberRefsStrings(t, db, roleRows) {
					if strings.HasPrefix(r, "reporter=") {
						reporter = append(reporter, r)
					}
				}
				if got := strings.Join(reporter, ","); got != c.role {
					t.Errorf("reporter role %q, want %q", got, c.role)
				}
				lines := memberRefsStrings(t, db, noticeRows)[notices:]
				for _, part := range c.journal {
					if n := countWith(lines, part); n != 1 {
						t.Errorf("journal lines with %q: %d of %q", part, n, lines)
					}
				}
			}
			migrate(at + 1)
			check()
			if c.silent != "" {
				for _, l := range memberRefsStrings(t, db, noticeRows)[notices:] {
					if strings.Contains(l, "Rights of the role "+c.silent) {
						t.Errorf("a false journal line: %q", l)
					}
				}
			}
			for _, r := range roles {
				if !slices.Contains(memberRefsStrings(t, db, roleRows), r) {
					t.Errorf("role %s is gone", r)
				}
			}
			for _, g := range defaults {
				if !slices.Contains(memberRefsStrings(t, db, defaultRows), g) {
					t.Errorf("right %s is lost", g)
				}
			}
			MustExec(t, db, `DELETE FROM schema_version WHERE version = `+Itoa(int64(at+1)))
			after := memberRefsStrings(t, db, noticeRows)
			migrate(at + 1)
			check()
			if again := memberRefsStrings(t, db, noticeRows); !slices.Equal(again, after) {
				t.Errorf("the second run wrote to the journal: %q", again)
			}
		})
	}
}

func countWith(lines []string, part string) (n int) {
	for _, l := range lines {
		if strings.Contains(l, part) {
			n++
		}
	}
	return n
}

func interrupted(t *testing.T, url string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	Must(t, err)
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	Must(t, err)
	Must(t, migrateStandardSchemePG(ctx, tx))
	Must(t, tx.Rollback(ctx))
}
