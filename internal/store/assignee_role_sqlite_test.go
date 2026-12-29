//go:build !pg

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationAssigneeRole(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	Must(t, err)
	conn, err := db.Conn(ctx)
	Must(t, err)
	for i := range 46 { // the state before migration 47
		Must(t, applyMigration(ctx, conn, i, migrations[i]))
	}
	conn.Close()
	before := seedRightsBefore(t, db)
	Must(t, db.Close())

	s, err := OpenStore(path, time.Hour)
	Must(t, err)
	defer s.Close()
	checkAssigneeRole(t, s, before)
	tx, err := s.DB.BeginTx(ctx, nil)
	Must(t, err)
	Must(t, migrateAssigneeRoleSQLite(ctx, tx))
	Must(t, tx.Commit())
	checkAssigneeRole(t, s, before)
}
