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

func TestPgMigrationSplitRights(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_rights_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	url := PgDBURL(raw, name)

	all := PgMigrations
	at := slices.Index(all, pgGoStep+"split-rights")
	PgMigrations = all[:at]
	err = MigratePG(ctx, url)
	PgMigrations = all
	Must(t, err)
	db, err := openPGDB(url)
	Must(t, err)
	changeDefaultScheme(t, db)
	before := seedOldGrants(t, db)
	Must(t, db.Close())

	Must(t, MigratePG(ctx, url))
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	checkSplitGrants(t, s, before)
	MustExec(t, s.DB, `DELETE FROM scheme_grants WHERE permission = 'plan'`)
	MustExec(t, s.DB, `DELETE FROM schema_version WHERE version > `+itoa(int64(at)))
	Must(t, MigratePG(ctx, url))
	if got := memberRefsStrings(t, s.DB, grantRows+` WHERE g.permission = 'plan'`); len(got) != 0 {
		t.Errorf("run again added: %v", got)
	}
}

func TestPgMigrationAssigneeRole(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_own_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	url := PgDBURL(raw, name)

	all := PgMigrations
	at := slices.Index(all, pgGoStep+"assignee-role")
	PgMigrations = all[:at]
	err = MigratePG(ctx, url)
	PgMigrations = all
	Must(t, err)
	db, err := openPGDB(url)
	Must(t, err)
	changeDefaultScheme(t, db)
	before := seedRightsBefore(t, db)
	Must(t, db.Close())

	Must(t, MigratePG(ctx, url))
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	checkAssigneeRole(t, s, before)
	MustExec(t, s.DB, `DELETE FROM schema_version WHERE version > `+itoa(int64(at)))
	Must(t, MigratePG(ctx, url))
	checkAssigneeRole(t, s, before)
}
