package store

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

const grantRows = `SELECT s.name || '/' || g.role || '/' || g.permission FROM scheme_grants g JOIN permission_schemes s ON s.id = g.scheme_id`

// The default scheme, an own scheme and a role without edit, as they were before the split.
func seedOldGrants(t *testing.T, db *sql.DB) []string {
	t.Helper()
	MustExec(t, db, `INSERT INTO roles(key, name) VALUES ('mover', 'Mover'), ('writer', 'Writer')`)
	MustExec(t, db, `INSERT INTO permission_schemes(id, name, is_default) VALUES (50, 'Own', false)`)
	for _, g := range [][2]string{{"browse", "mover"}, {"transition", "mover"}, {"browse", "writer"}, {"edit", "writer"}} {
		MustExec(t, db, `INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (50, '`+g[0]+`', '`+g[1]+`')`)
	}
	return memberRefsStrings(t, db, grantRows)
}

func checkSplitGrants(t *testing.T, s *Store, before []string) {
	t.Helper()
	want := slices.Clone(before)
	for _, g := range before {
		if rest, ok := cutSuffix(g, "/edit"); ok {
			for _, p := range splitFromEdit {
				want = append(want, rest+"/"+p)
			}
		}
	}
	// the empty Contributor is filled by the standard scheme step
	got := memberRefsStrings(t, s.DB, grantRows+` WHERE s.name <> 'Limited contributor' AND g.role <> 'contributor'`)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("grants: %v, want %v", got, want)
	}
	// every effective right after equals the one before, edit standing for the split ones
	for _, role := range []string{issue.RoleKeyAdministrator, issue.RoleKeyDeveloper, issue.RoleKeyViewer, "mover", "writer"} {
		for _, scheme := range []string{"Default", "Own"} {
			had := slices.Contains(before, scheme+"/"+role+"/edit")
			for _, p := range splitFromEdit {
				if has := slices.Contains(got, scheme+"/"+role+"/"+p); has != had {
					t.Errorf("%s/%s/%s = %v, edit was %v", scheme, role, p, has, had)
				}
			}
		}
	}
}

func cutSuffix(s, suffix string) (string, bool) {
	if len(s) > len(suffix) && s[len(s)-len(suffix):] == suffix {
		return s[:len(s)-len(suffix)], true
	}
	return "", false
}

func TestFreshBoardGrants(t *testing.T) {
	s := NewTestStore(t)
	want := standardRows()
	got := memberRefsStrings(t, s.DB, grantRows)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("fresh: %v, want %v", got, want)
	}
	if lines := memberRefsStrings(t, s.DB, `SELECT text FROM audit WHERE author = 'migration'`); len(lines) != 0 {
		t.Errorf("a new board has journal lines: %q", lines)
	}
	rows, err := s.PermissionRepo().Schemes(context.Background())
	Must(t, err)
	if len(rows) != 1 || !slices.Contains(rows[0].Grants[issue.PermPlan], issue.RoleKeyDeveloper) {
		t.Errorf("developer does not plan: %+v", rows)
	}
}
