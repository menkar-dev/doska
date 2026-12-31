package store

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// The upgrade from 0.11.0 with fields and values in place, and the file once more by itself.
func TestPgUpgradeToCustomFields(t *testing.T) {
	raw := PgAdminURL(t)
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	defer func() { PgMigrations = all }()
	db := PgRandName("tb_fields_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+db)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
	url := PgDBURL(raw, db)

	// what 0.11.0 brings a database to
	PgMigrations = all[:slices.Index(all, "schema_pg_035_custom_fields.sql")]
	Must(t, MigratePG(ctx, url))
	old, err := openPGDB(url)
	Must(t, err)
	defer old.Close()
	const lists = `{"cf_dod": [{"id": "a1", "text": "Tests", "required": true, "done": true}], "cf_dor": []}`
	for _, q := range []string{
		`INSERT INTO projects(key, name, workflow_id, created_at) SELECT 'a', 'a', id, now() FROM workflows WHERE is_default`,
		`UPDATE fields SET config = '{"projects":{"a":{"enabled":true,"mode":"warn"}}}' WHERE key = 'cf_dod'`,
		`INSERT INTO tasks(id, title, project, status_id, rank, created_at, updated_at, search, custom)
			SELECT v.id, 't' || v.id, 'a', (SELECT s.id FROM workflow_statuses s JOIN workflows w ON w.id = s.workflow_id
				WHERE w.is_default AND s.category = 'backlog' ORDER BY s.pos LIMIT 1), CAST(v.id AS TEXT),
				'2026-12-01T00:00:00Z', '2026-12-02T00:00:00Z', 't', CAST(v.custom AS jsonb)
			FROM (VALUES (1, '` + lists + `'), (2, '{}')) AS v(id, custom)`,
	} {
		MustExec(t, old, q)
	}
	fields := func(q Querier) string {
		var s string
		Must(t, q.QueryRowContext(ctx, `SELECT string_agg(key || name || type || config || COALESCE(archived_at::text, ''), '|' ORDER BY key) FROM fields
			WHERE type = 'checklist'`).Scan(&s))
		return s
	}
	tasks := func(q Querier) string {
		var s string
		Must(t, q.QueryRowContext(ctx, `SELECT string_agg(id || custom::text || updated_at::text, '|' ORDER BY id) FROM tasks`).Scan(&s))
		return s
	}
	wasFields, wasTasks := fields(old), tasks(old)

	PgMigrations = all
	Must(t, MigratePG(ctx, url))
	Must(t, MigratePG(ctx, url))
	pgApplyFile(t, old, "schema_pg_035_custom_fields.sql")
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	if got := fields(s.DB); got != wasFields {
		t.Errorf("definitions: %s, were %s", got, wasFields)
	}
	if got := tasks(s.DB); got != wasTasks {
		t.Errorf("issues: %s, were %s", got, wasTasks)
	}
	task, err := s.Get(ctx, 1)
	Must(t, err)
	if b := task.Fields["cf_dod"]; b == nil || b.Progress.Done != 1 || len(task.Values) != 0 {
		t.Errorf("the checklist after the upgrade: %+v %v", b, task.Values)
	}

	// the binary before this step does not take the new database
	PgMigrations = all[:len(all)-1]
	if _, err := OpenPG(url, time.Hour); err == nil || !strings.Contains(err.Error(), "schema") {
		t.Errorf("the previous version opened the database: %v", err)
	}
}
