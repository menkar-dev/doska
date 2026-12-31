package store

import (
	"context"
	"maps"
	"slices"
	"testing"
)

const issueTypesStep = "schema_pg_038_issue_types.sql"

func TestPgMigrationIssueTypes(t *testing.T) {
	ctx := context.Background()
	url, db := pgBoard(t, PgMigrations[:slices.Index(PgMigrations, issueTypesStep)])
	for _, q := range []string{
		pgSetupProjects,
		`INSERT INTO projects(key, name, workflow_id, created_at, archived_at) VALUES ('old', 'Old', 1, now(), now())`,
		`INSERT INTO tasks(id, title, project, status_id, type, priority, points, value, rank, created_at, updated_at)
			SELECT 1, 't', 'p', (SELECT min(id) FROM workflow_statuses), 'bug', 2, 1, 1, 'a', now(), now()`,
	} {
		MustExec(t, db, q)
	}
	before := pgCounts(t, db)
	Must(t, MigratePG(ctx, url))

	const sets = `SELECT project || ' ' || type || ' ' || is_default FROM project_issue_types ORDER BY project, type`
	var want []string
	for _, p := range []string{"old", "p", "q"} {
		for _, typ := range []string{"bug false", "epic false", "story false", "subtask false", "task true"} {
			want = append(want, p+" "+typ)
		}
	}
	if got := pgQueryStrings(t, db, sets); !slices.Equal(got, want) {
		t.Errorf("sets: %v", got)
	}
	after := pgCounts(t, db)
	for tb, n := range before {
		if after[tb] != n {
			t.Errorf("%s: %d rows, was %d", tb, after[tb], n)
		}
	}
	schema := pgSchemaSnapshot(t, db)

	_, fresh := pgBoard(t, PgMigrations)
	if clean := pgSchemaSnapshot(t, fresh); !slices.Equal(clean, schema) {
		t.Errorf("fresh base differs from the migrated one:\n%v\n%v", clean, schema)
	}

	// what an administrator removed stays removed
	MustExec(t, db, `DELETE FROM project_issue_types WHERE project = 'p' AND type = 'bug'`)
	after = pgCounts(t, db)
	pgApplyFile(t, db, issueTypesStep)
	if again := pgSchemaSnapshot(t, db); !slices.Equal(again, schema) {
		t.Errorf("a second run changed the schema:\n%v", again)
	}
	if !maps.Equal(pgCounts(t, db), after) {
		t.Errorf("a second run changed the rows: %v", pgCounts(t, db))
	}
}
