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

func TestMigration43AssigneeLink(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	Must(t, err)
	conn, err := db.Conn(ctx)
	Must(t, err)
	for i := range 42 {
		Must(t, applyMigration(ctx, conn, i, migrations[i]))
	}
	conn.Close()
	before := seedUnlinkedAssignees(t, db)
	Must(t, db.Close())

	s, err := OpenStore(path, time.Hour)
	Must(t, err)
	checkAssigneeMigration(t, s, before)
	tx, err := s.DB.BeginTx(ctx, nil)
	Must(t, err)
	Must(t, migrateAssigneeLinkSQLite(ctx, tx))
	Must(t, tx.Commit())
	checkAssigneeMigration(t, s, before)
	Must(t, s.Close())
}

func TestAssigneeLinkFollowsUserRemoval(t *testing.T) {
	s := NewTestStore(t)
	MustExec(t, s.DB, `INSERT INTO users(username, author, name, created_at) VALUES ('nia', 'nia', '', 'x')`)
	id := Mk(t, s, "t", func(n *NewTask) { n.Assignee = "nia" })
	MustExec(t, s.DB, `DELETE FROM users WHERE username = 'nia'`)
	got := memberRefsStrings(t, s.DB, `SELECT assignee || ':' || COALESCE(assignee_id, 0) FROM tasks`)
	if !slices.Equal(got, []string{"nia:0"}) {
		t.Fatalf("task %d: %v", id, got)
	}
}

func TestMigration45SplitRights(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	Must(t, err)
	conn, err := db.Conn(ctx)
	Must(t, err)
	for i := range 43 {
		Must(t, applyMigration(ctx, conn, i, migrations[i]))
	}
	conn.Close()
	before := seedOldGrants(t, db)
	Must(t, db.Close())

	s, err := OpenStore(path, time.Hour)
	Must(t, err)
	defer s.Close()
	checkSplitGrants(t, s, before)
	// a right removed by the administrator stays removed when the step runs again
	MustExec(t, s.DB, `DELETE FROM scheme_grants WHERE permission = 'plan'`)
	tx, err := s.DB.BeginTx(ctx, nil)
	Must(t, err)
	Must(t, migrateSplitRightsSQLite(ctx, tx))
	Must(t, tx.Commit())
	if got := memberRefsStrings(t, s.DB, grantRows+` WHERE g.permission = 'plan'`); len(got) != 0 {
		t.Errorf("run again added: %v", got)
	}
}
