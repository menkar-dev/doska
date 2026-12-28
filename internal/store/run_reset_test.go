package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

var oldRunnerToken = issue.RunnerTokenScheme + strings.Repeat("a", 12) + "_" + strings.Repeat("b", 64)

// seedOldLaunch leaves what a launch build leaves: its own home mark, a launcher, a runner and a queued run.
func seedOldLaunch(t *testing.T, s *Store) (task int64) {
	t.Helper()
	settle(t, s, false)
	kept, err := s.Create(context.Background(), NewTask{Title: "kept"})
	Must(t, err)
	hash := sha256.Sum256([]byte(strings.Repeat("b", 64)))
	const at = "2026-01-01T00:00:00Z"
	MustExec(t, s.DB, `INSERT INTO launch_people(user_id, allowed_by, allowed_at) SELECT MIN(id), 'owner', '`+at+`' FROM users`)
	MustExec(t, s.DB, `INSERT INTO runners(name, prefix, hash, created_by, created_at) VALUES ('pc', '`+
		strings.Repeat("a", 12)+`', '`+hex.EncodeToString(hash[:])+`', 'owner', '`+at+`')`)
	MustExec(t, s.DB, `INSERT INTO agent_runs(task_id, project, state, started_by, created_at)
		SELECT id, project, 'queued', 'owner', '`+at+`' FROM tasks`)
	_, err = issue.RunnerByToken(context.Background(), s.UserUnits(), s.RunRepo(), oldRunnerToken, s.Now())
	Must(t, err)
	return kept.ID
}

func checkLaunchReset(t *testing.T, s *Store, task int64) {
	t.Helper()
	settle(t, s, true)
	for q, want := range map[string]string{
		`SELECT CAST(COUNT(*) AS TEXT) FROM launch_people`: "0",
		`SELECT state FROM agent_runs`:                     "stopped",
		`SELECT name FROM runners`:                         "pc",
		`SELECT title FROM tasks`:                          "kept",
	} {
		var got string
		Must(t, s.DB.QueryRow(q).Scan(&got))
		if got != want {
			t.Fatalf("%s: %q, want %q", q, got, want)
		}
	}
	if _, err := issue.RunnerByToken(context.Background(), s.UserUnits(), s.RunRepo(), oldRunnerToken, s.Now()); !errors.Is(err, issue.ErrRunnerToken) {
		t.Fatalf("old runner token: %v", err)
	}
	if _, err := s.Detail(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	settle(t, s, false)
}
