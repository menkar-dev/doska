package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestPgUpgradeToTheDraftSprint(t *testing.T) {
	raw := PgAdminURL(t)
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	defer func() { PgMigrations = all }()

	const issues = `INSERT INTO tasks(id, title, project, status_id, rank, created_at, updated_at, sprint, next_sprint)
		SELECT v.id, 't' || v.id, v.project, (SELECT s.id FROM workflow_statuses s JOIN workflows w ON w.id = s.workflow_id
			WHERE w.is_default AND s.category = v.category ORDER BY s.pos LIMIT 1),
			CAST(v.id AS TEXT), '2026-12-01T00:00:00Z', '2026-12-02T00:00:00Z', v.sprint, v.next
		FROM (VALUES %s) AS v(id, project, category, sprint, next)`
	for name, c := range map[string]struct {
		rows   string
		drafts int
		held   []int
	}{
		"nothing marked":   {`(1, 'a', 'backlog', CAST(NULL AS bigint), 0), (2, 'a', 'active', 7, 0)`, 0, nil},
		"open and done":    {`(1, 'a', 'backlog', CAST(NULL AS bigint), 1), (2, 'a', 'done', NULL, 1), (3, 'a', 'backlog', NULL, 0)`, 1, []int{1, 2}},
		"archived project": {`(1, 'old', 'backlog', CAST(NULL AS bigint), 1), (2, 'a', 'backlog', NULL, 1)`, 1, []int{1, 2}},
		"several projects and a demo": {`(1, 'a', 'backlog', CAST(NULL AS bigint), 1), (2, 'b', 'active', NULL, 1),
			(3, 'demo', 'backlog', NULL, 1), (4, 'demo', 'active', 7, 0)`, 1, []int{1, 2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			db := PgRandName("tb_draft_")
			_, err := admin.ExecContext(ctx, `CREATE DATABASE `+db)
			Must(t, err)
			t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
			url := PgDBURL(raw, db)

			PgMigrations = all[:slices.Index(all, "schema_pg_032_draft_sprint.sql")]
			Must(t, MigratePG(ctx, url))
			old, err := openPGDB(url)
			Must(t, err)
			defer old.Close()
			for _, q := range []string{
				`INSERT INTO projects(key, name, workflow_id, created_at, archived_at) SELECT v.key, v.key, w.id, now(), v.gone
					FROM (VALUES ('a', NULL), ('b', NULL), ('demo', NULL), ('old', now())) AS v(key, gone), workflows w WHERE w.is_default`,
				`INSERT INTO sprints(id, name, state, created_at) VALUES (7, 'Sprint 7', 'planned', now())`,
				`SELECT setval(pg_get_serial_sequence('sprints', 'id'), 7)`,
				`INSERT INTO demo_state(id, state, manifest, at) VALUES (1, 'installed', '{"project":"demo","sprints":[7]}', now())
					ON CONFLICT (id) DO UPDATE SET state = excluded.state, manifest = excluded.manifest`,
				fmt.Sprintf(issues, c.rows),
			} {
				MustExec(t, old, q)
			}
			PgMigrations = all
			Must(t, MigratePG(ctx, url))
			Must(t, MigratePG(ctx, url))
			s, err := OpenPG(url, time.Hour)
			Must(t, err)
			defer s.Close()

			var held []int
			rows, err := s.DB.Query(`SELECT id FROM tasks WHERE sprint IN (SELECT id FROM sprint_rows WHERE state = 'draft') ORDER BY id`)
			Must(t, err)
			for rows.Next() {
				var id int
				Must(t, rows.Scan(&id))
				held = append(held, id)
			}
			rows.Close()
			if n, _ := drafts(t, s); n != c.drafts || !slices.Equal(held, c.held) {
				t.Fatalf("drafts %d holding %v, want %d %v", n, held, c.drafts, c.held)
			}
			var column, touched, seen int
			Must(t, s.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'tasks' AND column_name = 'next_sprint'),
				(SELECT COUNT(*) FROM tasks WHERE updated_at <> '2026-12-02T00:00:00Z'),
				(SELECT COUNT(*) FROM sprint_members m JOIN sprint_rows r ON r.id = m.sprint_id WHERE r.state = 'draft')`).Scan(&column, &touched, &seen))
			if column != 0 || touched != 0 || seen != 0 {
				t.Fatalf("column %d, touched %d, draft members %d", column, touched, seen)
			}
			var lost, granted bool
			Must(t, s.DB.QueryRow(`SELECT EXISTS (SELECT attname FROM pg_attribute WHERE attrelid = 'sprint_rows'::regclass AND attnum > 0 AND NOT attisdropped
					EXCEPT SELECT attname FROM pg_attribute WHERE attrelid = 'sprints'::regclass AND attnum > 0),
				has_table_privilege('taskboard_app', 'sprints', 'SELECT, INSERT, UPDATE, DELETE')`).Scan(&lost, &granted))
			if lost || !granted {
				t.Fatalf("the view sprints: lacks a column of sprint_rows %v, open to the app %v", lost, granted)
			}
			if _, err := s.DB.Exec(`UPDATE sprints SET name = '', state = 'draft' WHERE id = 7`); err == nil {
				t.Fatal("a sprint became a draft through the view")
			}
			// the run again from an earlier step, as branch-catch-up does, brings the column back and takes it away
			MustExec(t, s.DB, `DELETE FROM schema_version WHERE version >= ?`, slices.Index(all, "schema_pg_016_next_sprint.sql")+1)
			Must(t, MigratePG(ctx, url))
			if n, after := drafts(t, s); n != c.drafts || after != len(c.held) {
				t.Fatalf("after a rerun: drafts %d holding %d", n, after)
			}
		})
	}
}
