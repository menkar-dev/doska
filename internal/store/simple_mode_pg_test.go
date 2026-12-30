package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// An existing board keeps its projects full, may already have a workflow called Simple and takes the migration twice.
func TestPgMigrationSimpleMode(t *testing.T) {
	raw := PgAdminURL(t)
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	db := PgRandName("tb_mode_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+db)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
	url := PgDBURL(raw, db)

	const file = "schema_pg_026_simple_mode.sql"
	all := PgMigrations
	defer func() { PgMigrations = all }()
	PgMigrations = all[:slices.Index(all, file)]
	Must(t, MigratePG(ctx, url))
	conn, err := openPGDB(url)
	Must(t, err)
	defer conn.Close()
	for _, q := range []string{
		`INSERT INTO workflows(name, created_at, updated_at) VALUES ('Simple', now(), now())`,
		`INSERT INTO projects(key, name, workflow_id, created_at, prefix) VALUES ('old', 'Old', 1, now(), 'OLD')`,
	} {
		_, err := conn.ExecContext(ctx, q)
		Must(t, err)
	}
	PgMigrations = all
	Must(t, MigratePG(ctx, url))
	pgApplyFile(t, conn, file)

	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	var mode string
	Must(t, s.DB.QueryRow(`SELECT mode FROM projects WHERE key = 'old'`).Scan(&mode))
	if mode != "full" {
		t.Fatalf("existing project: %q", mode)
	}
	_, err = issue.CreateProject(ctx, s.AdminRepo(), issue.ProjectInput{Key: "fresh", Mode: issue.ModeSimple, Author: "test"})
	Must(t, err)
}
