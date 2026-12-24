//go:build pg && !ui

package store

import (
	"context"
	"slices"
	"testing"
)

func TestPgDemoMigration(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	state := func(url string) string {
		db, err := openPGDB(url)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		s, _, err := demoRead(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, upgraded := range []bool{false, true} {
		name := PgRandName("tb_demo_")
		if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
		url := PgDBURL(raw, name)
		if upgraded {
			all := PgMigrations
			PgMigrations = all[:slices.Index(all, "schema_pg_012_demo.sql")]
			err := MigratePG(ctx, url)
			PgMigrations = all
			if err != nil {
				t.Fatal(err)
			}
		}
		want := "pending"
		if upgraded {
			want = ""
		}
		for range 2 {
			if err := MigratePG(ctx, url); err != nil {
				t.Fatal(err)
			}
			if got := state(url); got != want {
				t.Fatalf("обновлена=%v: состояние демо %q, ждали %q", upgraded, got, want)
			}
		}
	}
}
