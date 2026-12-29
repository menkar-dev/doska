package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

// Connections, links and the tokens of projects survive the move to git servers.
func TestPgUpgradeGitServers(t *testing.T) {
	raw := PgAdminURL(t)
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	defer func() { PgMigrations = all }()
	db := PgRandName("tb_git_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+db)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
	url := PgDBURL(raw, db)

	PgMigrations = all[:slices.Index(all, "schema_pg_024_git_servers.sql")]
	Must(t, MigratePG(ctx, url))
	conn, err := openPGDB(url)
	Must(t, err)
	defer conn.Close()
	for _, q := range []string{
		`INSERT INTO git_repos(project, name, host, prefix, hash, created_at, last_at) VALUES ('infra', 'api', 'laptop', 'p1', 'h1', now(), now()),
			('infra', 'other', 'laptop', 'p2', 'h2', now(), NULL)`,
		`INSERT INTO git_remotes(repo_id, suggested, github, error) SELECT id, 'a/api', 'a/api', 'access' FROM git_repos WHERE prefix = 'p1'`,
		`INSERT INTO git_remotes(repo_id, suggested) SELECT id, 'a/other' FROM git_repos WHERE prefix = 'p2'`,
		`INSERT INTO git_github(project, token) VALUES ('infra', 'sealed')`,
		`INSERT INTO git_pulls(repo_id, number, title, state, tests, branch, head) SELECT id, 5, 't', 'open', '', 'b', 'h' FROM git_repos WHERE prefix = 'p1'`,
	} {
		_, err := conn.ExecContext(ctx, q)
		Must(t, err)
	}
	PgMigrations = all
	Must(t, MigratePG(ctx, url))
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()

	rows, err := s.GitRepo().GitRemotes(ctx, "infra")
	Must(t, err)
	if len(rows) != 2 || rows[0].Server != "github" || rows[0].Path != "a/api" || rows[0].Error != "" || !rows[0].Hook ||
		rows[1].Path != "" || rows[1].Suggested != "a/other" {
		t.Fatalf("connections: %+v", rows)
	}
	sealed, found, err := s.GitRepo().GitProjectToken(ctx, "infra", "github")
	Must(t, err)
	if !found || sealed != "sealed" {
		t.Fatalf("project token: %q %v", sealed, found)
	}
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM git_pulls`).Scan(&n))
	if n != 1 {
		t.Fatalf("pull requests: %d", n)
	}
}
