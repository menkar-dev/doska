package store

import (
	"database/sql"
	"slices"
	"testing"
)

const assigneeTexts = `SELECT title || ':' || assignee FROM tasks`

// Raw rows of a schema before the link: two names with a user, two without.
func seedUnlinkedAssignees(t *testing.T, db *sql.DB) []string {
	t.Helper()
	MustExec(t, db, `INSERT INTO users(username, author, name, created_at) VALUES ('nia', 'nia', '', '2026-01-01T00:00:00.000Z')`)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'P', 1, '2026-01-01T00:00:00.000Z')`)
	for i, who := range []string{"nia", "gone-bot", "gone-bot", "Nia", ""} {
		n := string(rune('1' + i))
		MustExec(t, db, `INSERT INTO tasks(project, title, assignee, rank, created_at, updated_at, status_id)
			SELECT 'p', 't`+n+`', '`+who+`', 'a`+n+`', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', MIN(id) FROM workflow_statuses`)
	}
	return memberRefsStrings(t, db, assigneeTexts)
}

func checkAssigneeMigration(t *testing.T, s *Store, before []string) {
	t.Helper()
	if got := memberRefsStrings(t, s.DB, assigneeTexts); !slices.Equal(got, before) {
		t.Errorf("texts changed: %v, were %v", got, before)
	}
	got := memberRefsStrings(t, s.DB, `SELECT t.title FROM tasks t JOIN users u ON u.id = t.assignee_id AND u.author = t.assignee`)
	if !slices.Equal(got, []string{"t1"}) {
		t.Errorf("linked: %v", got)
	}
	notes := memberRefsStrings(t, s.DB, `SELECT text FROM audit WHERE subject = 'assignee'`)
	want := `Assignee names with no user, left as text without a link (2): "Nia" (issues: 1); "gone-bot" (issues: 2)`
	if !slices.Equal(notes, []string{want}) {
		t.Errorf("journal: %q", notes)
	}
}
