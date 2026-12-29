package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestUpgradeToGit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.db")
	s, err := OpenStore(path, time.Hour)
	Must(t, err)
	Must(t, ErrOnly(s.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"})))
	task := Mk(t, s, "kept", func(n *NewTask) { n.Project = "infra" })
	for _, table := range []string{"git_pull_links", "git_pulls", "git_github", "git_remotes", "git_commits", "git_branches", "git_repos"} {
		MustExec(t, s.DB, `DROP TABLE `+table)
	}
	MustExec(t, s.DB, `PRAGMA user_version = 49`)
	Must(t, s.Close())

	// twice: a lowered user_version must not fail the replay
	for range 2 {
		s, err = OpenStore(path, time.Hour)
		Must(t, err)
		MustExec(t, s.DB, `INSERT INTO git_repos(project, prefix, hash, created_at) VALUES ('infra', 'p', 'h', '2026-01-01T00:00:00.000Z') ON CONFLICT (prefix) DO NOTHING`)
		MustExec(t, s.DB, fmt.Sprintf(`INSERT INTO git_branches(repo_id, task_id, branch, updated_at) VALUES (1, %d, 'b', '2026-01-01T00:00:00.000Z') ON CONFLICT DO NOTHING`, task))
		MustExec(t, s.DB, `PRAGMA user_version = 49`)
		Must(t, s.Close())
	}

	s, err = OpenStore(path, time.Hour)
	Must(t, err)
	defer s.Close()
	MustExec(t, s.DB, `DELETE FROM git_repos`)
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM git_branches`).Scan(&n))
	if n != 0 {
		t.Fatal("branches outlive their repository")
	}
}
