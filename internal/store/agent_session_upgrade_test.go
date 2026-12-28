//go:build !pg && !ui

package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestUpgradeToAgentSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.db")
	ctx := context.Background()
	check := func(s *Store, mode string) {
		t.Helper()
		got, err := s.SharedTokenDefault(ctx)
		Must(t, err)
		if got != mode {
			t.Fatalf("shared token default %q, want %q", got, mode)
		}
		var n int
		Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM agent_sessions`).Scan(&n))
		Must(t, s.DB.QueryRow(`SELECT COUNT(lease_session) FROM agent_profiles`).Scan(&n))
	}
	s, err := OpenStore(path, time.Hour)
	Must(t, err)
	check(s, "off")
	MustExec(t, s.DB, `DROP TABLE agent_sessions`)
	MustExec(t, s.DB, `ALTER TABLE agent_profiles DROP COLUMN lease_session`)
	MustExec(t, s.DB, `DELETE FROM fields WHERE key = 'shared_default'`)
	MustExec(t, s.DB, `PRAGMA user_version = 45`)
	Must(t, s.Close())

	for range 2 {
		s, err = OpenStore(path, time.Hour)
		Must(t, err)
		check(s, "warn")
		// a lowered version replays the step over the existing column
		MustExec(t, s.DB, `PRAGMA user_version = 45`)
		Must(t, s.Close())
	}
}
