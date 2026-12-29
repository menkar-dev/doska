//go:build pg && !ui

package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPgInterruptedNewBoardStaysNew(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_fresh_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	url := PgDBURL(raw, name)

	all, step := PgMigrations, pgGoStep+"test-stop"
	defer func() { PgMigrations = all; delete(pgGoSteps, step) }()
	PgMigrations = append(all[:len(all):len(all)], step)
	pgGoSteps[step] = func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `CREATE FUNCTION stop_fresh() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'stop'; END $$;
			CREATE TRIGGER stop_fresh BEFORE UPDATE ON fields FOR EACH ROW EXECUTE FUNCTION stop_fresh()`)
		return err
	}
	if err := MigratePG(ctx, url); err == nil {
		t.Fatal("шаги новой доски должны упасть")
	}
	pgGoSteps[step] = func(context.Context, pgx.Tx) error { return nil }
	Must(t, MigratePG(ctx, url))
	db, err := openPGDB(url)
	Must(t, err)
	defer db.Close()
	var shared, demo string
	var marker bool
	Must(t, db.QueryRowContext(ctx, `SELECT config::text FROM fields WHERE key = 'shared_default'`).Scan(&shared))
	Must(t, db.QueryRowContext(ctx, `SELECT state FROM demo_state`).Scan(&demo))
	Must(t, db.QueryRowContext(ctx, `SELECT to_regclass('public.fresh_init') IS NOT NULL`).Scan(&marker))
	if shared != `"off"` || demo != "pending" || marker {
		t.Fatalf("shared_default=%s demo=%s метка=%t", shared, demo, marker)
	}
}
