package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

const grantRows = `SELECT s.name || '/' || g.role || '/' || g.permission FROM scheme_grants g JOIN permission_schemes s ON s.id = g.scheme_id`

func TestFreshBoardGrants(t *testing.T) {
	s := NewTestStore(t)
	want := standardRows()
	got := memberRefsStrings(t, s.DB, grantRows)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("fresh: %v, want %v", got, want)
	}
	roles := memberRefsStrings(t, s.DB, `SELECT key || '=' || name FROM roles`)
	for _, r := range []string{"administrator=Project owner", "contributor=Contributor", "developer=Developer", "viewer=Viewer"} {
		if !slices.Contains(roles, r) {
			t.Errorf("no %q in %v", r, roles)
		}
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
