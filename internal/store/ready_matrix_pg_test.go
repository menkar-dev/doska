//go:build pg && !ui

package store

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPgMigrationReadyMatrix(t *testing.T) {
	raw := os.Getenv("PG_TEST_URL")
	if raw == "" {
		t.Skip("PG_TEST_URL is not set")
	}
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	at := slices.Index(all, pgGoStep+"ready-matrix")
	for name, check := range map[string]func(*testing.T, *sql.DB, func() *sql.DB, func()){"rights": checkReadyUpgrade, "taken": checkReadyTaken} {
		t.Run(name, func(t *testing.T) {
			dbName := PgRandName("tb_matrix_")
			_, err := admin.ExecContext(ctx, `CREATE DATABASE `+dbName)
			Must(t, err)
			t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+dbName+` WITH (FORCE)`) })
			url := PgDBURL(raw, dbName)

			PgMigrations = slices.Clone(all[:at])
			err = MigratePG(ctx, url)
			PgMigrations = all
			Must(t, err)
			old, err := openPGDB(url)
			Must(t, err)
			defer old.Close()
			check(t, old, func() *sql.DB {
				Must(t, MigratePG(ctx, url))
				s, err := OpenPG(url, time.Hour)
				Must(t, err)
				t.Cleanup(func() { s.Close() })
				return s.DB
			}, func() {
				conn, err := pgx.Connect(ctx, url)
				Must(t, err)
				defer conn.Close(ctx)
				tx, err := conn.Begin(ctx)
				Must(t, err)
				Must(t, migrateReadyMatrixPG(ctx, tx))
				Must(t, tx.Commit(ctx))
			})
		})
	}
}
