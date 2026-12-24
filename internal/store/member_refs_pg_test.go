//go:build pg && !ui

package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestPgMigration17MemberRefs(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_refs_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	url := PgDBURL(raw, name)

	all := PgMigrations
	PgMigrations = all[:slices.Index(all, pgGoStep+"member-refs")]
	err = MigratePG(ctx, url)
	PgMigrations = all
	Must(t, err)
	db, err := openPGDB(url)
	Must(t, err)
	before := seedMemberRefs(t, db)
	Must(t, db.Close())

	Must(t, MigratePG(ctx, url))
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	checkMemberRefs(t, s, before)
	rows := `SELECT project || ':' || role FROM project_role_members`
	members := memberRefsStrings(t, s.DB, rows)
	// Повторный накат: версии с №14 откатываются и проходят заново.
	MustExec(t, s.DB, `DELETE FROM schema_version WHERE version >= 14`)
	Must(t, MigratePG(ctx, url))
	if got := memberRefsStrings(t, s.DB, rows); !slices.Equal(got, members) {
		t.Fatalf("повторный накат: %v, было %v", got, members)
	}
}
