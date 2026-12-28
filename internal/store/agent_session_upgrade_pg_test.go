//go:build pg && !ui

package store

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"
)

func TestPgUpgradeToAgentSessions(t *testing.T) {
	raw := os.Getenv("PG_TEST_URL")
	if raw == "" {
		t.Skip("PG_TEST_URL is not set")
	}
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	before := all[:slices.Index(all, "schema_pg_020_agent_tokens.sql")]
	for name, c := range map[string]struct {
		first []string
		mode  string
	}{"existing": {before, "warn"}, "new": {all, "off"}} {
		t.Run(name, func(t *testing.T) {
			db := PgRandName("tb_agents_")
			_, err := admin.ExecContext(ctx, `CREATE DATABASE `+db)
			Must(t, err)
			t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
			url := PgDBURL(raw, db)

			PgMigrations = slices.Clone(c.first)
			err = MigratePG(ctx, url)
			PgMigrations = all
			Must(t, err)
			Must(t, MigratePG(ctx, url))

			s, err := OpenPG(url, time.Hour)
			Must(t, err)
			defer s.Close()
			got, err := s.SharedTokenDefault(ctx)
			Must(t, err)
			if got != c.mode {
				t.Fatalf("shared token default %q, want %q", got, c.mode)
			}
			var n int
			Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM agent_sessions`).Scan(&n))
			Must(t, s.DB.QueryRow(`SELECT COUNT(lease_session) FROM agent_profiles`).Scan(&n))
		})
	}
}
