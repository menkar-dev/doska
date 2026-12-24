//go:build !pg

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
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
	const rows = `SELECT project || ':' || COALESCE(group_key, CAST(user_id AS TEXT)) || ':' || role FROM project_role_members`
	const notes = `SELECT id || ':' || text FROM audit WHERE subject = 'project_role_members'`
	members, audit := memberRefsStrings(t, s.DB, rows), memberRefsStrings(t, s.DB, notes)
	// Повторный накат с любой более ранней версии ничего не меняет.
	MustExec(t, s.DB, `PRAGMA user_version = 34`)
	Must(t, s.Close())
	s, err = OpenStore(path, time.Hour)
	Must(t, err)
	defer s.Close()
	if got := memberRefsStrings(t, s.DB, rows); !slices.Equal(got, members) {
		t.Errorf("повторный накат: %v, было %v", got, members)
	}
	if got := memberRefsStrings(t, s.DB, notes); !slices.Equal(got, audit) {
		t.Errorf("журнал после повторного наката: %v, было %v", got, audit)
	}
}
