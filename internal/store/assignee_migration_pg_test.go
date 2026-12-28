//go:build pg && !ui

package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestPgMigrationAssigneeLink(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_assignee_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	url := PgDBURL(raw, name)

	all := PgMigrations
	at := slices.Index(all, pgGoStep+"assignee-link")
	PgMigrations = all[:at]
	err = MigratePG(ctx, url)
	PgMigrations = all
	Must(t, err)
	db, err := openPGDB(url)
	Must(t, err)
	before := seedUnlinkedAssignees(t, db)
	Must(t, db.Close())

	Must(t, MigratePG(ctx, url))
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	checkAssigneeMigration(t, s, before)
	MustExec(t, s.DB, `DELETE FROM schema_version WHERE version > `+itoa(int64(at)))
	Must(t, MigratePG(ctx, url))
	checkAssigneeMigration(t, s, before)
}
