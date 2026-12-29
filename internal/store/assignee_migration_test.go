package store

import (
	"slices"
	"testing"
)

func TestAssigneeLinkFollowsUserRemoval(t *testing.T) {
	s := NewTestStore(t)
	MustExec(t, s.DB, `INSERT INTO users(username, author, name, created_at) VALUES ('nia', 'nia', '', '2026-01-01T00:00:00Z')`)
	id := Mk(t, s, "t", func(n *NewTask) { n.Assignee = "nia" })
	MustExec(t, s.DB, `DELETE FROM users WHERE username = 'nia'`)
	got := memberRefsStrings(t, s.DB, `SELECT assignee || ':' || COALESCE(assignee_id, 0) FROM tasks`)
	if !slices.Equal(got, []string{"nia:0"}) {
		t.Fatalf("task %d: %v", id, got)
	}
}
