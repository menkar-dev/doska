//go:build !pg

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMigration37MemberRefs(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	Must(t, err)
	conn, err := db.Conn(ctx)
	Must(t, err)
	for i := range 36 {
		Must(t, applyMigration(ctx, conn, i, migrations[i]))
	}
	conn.Close()
	before := seedMemberRefs(t, db)
	Must(t, db.Close())

	s, err := OpenStore(path, time.Hour)
	Must(t, err)
	checkMemberRefs(t, s, before)
	members := memberRefsStrings(t, s.DB, `SELECT project || ':' || role FROM project_role_members`)
	// Повторный накат с любой более ранней версии ничего не меняет.
	MustExec(t, s.DB, `PRAGMA user_version = 34`)
	Must(t, s.Close())
	s, err = OpenStore(path, time.Hour)
	Must(t, err)
	defer s.Close()
	if got := memberRefsStrings(t, s.DB, `SELECT project || ':' || role FROM project_role_members`); len(got) != len(members) {
		t.Fatalf("повторный накат: %v, было %v", got, members)
	}
}
