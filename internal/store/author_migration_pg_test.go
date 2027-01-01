package store

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

const matrixStamp = `'2026-01-01T00:00:00.000Z'`

func TestPgMigrationAuthor(t *testing.T) {
	ctx := context.Background()
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_own_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	url := PgDBURL(raw, name)

	all := PgMigrations
	at := slices.Index(all, pgGoStep+"author-link")
	PgMigrations = all[:at]
	err = MigratePG(ctx, url)
	PgMigrations = all
	Must(t, err)
	db, err := openPGDB(url)
	Must(t, err)
	changeDefaultScheme(t, db)
	before := seedRightsBefore(t, db)
	MustExec(t, db, `INSERT INTO users(id, username, author, name, kind, created_at) VALUES (73, 'bot-a', 'bot-a', '', 'agent', `+matrixStamp+`), (74, 'bot-b', 'bot-b', '', 'agent', `+matrixStamp+`)`)
	MustExec(t, db, `INSERT INTO agent_profiles(user_id, alias_of) VALUES (73, 74)`)
	for i, authors := range [][]string{{"ivy", "oak"}, {"ghost", "ivy"}, {"bot-a"}, {}} {
		MustExec(t, db, `INSERT INTO tasks(id, title, status_id, project, priority, rank, created_at, updated_at, search, type, seq)
			SELECT ?, 't', MIN(id), 'alpha', 2, ?, `+matrixStamp+`, `+matrixStamp+`, '', 'task', ? FROM workflow_statuses WHERE workflow_id = 1`, 900+i, string(rune('a'+i)), i+1)
		for _, a := range authors {
			MustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'comment', ?, 'x', `+matrixStamp+`)`, 900+i, a)
		}
	}
	grants := memberRefsStrings(t, db, grantRows)
	Must(t, db.Close())

	check := func(s *Store) {
		t.Helper()
		got := memberRefsStrings(t, s.DB, `SELECT id || ':' || COALESCE(CAST(author_id AS TEXT), '-') || ':' || updated_at FROM tasks ORDER BY id`)
		for i, want := range []string{"900:71:", "901:-:", "902:74:", "903:-:"} {
			if len(got) != 4 || !strings.HasPrefix(got[i], want) || !strings.Contains(got[i], "2026-01-01") {
				t.Errorf("authors: %v", got)
				break
			}
		}
		if rows := memberRefsStrings(t, s.DB, grantRows); !slices.Equal(rows, grants) {
			t.Errorf("grants changed: %v, were %v", rows, grants)
		}
		if rights := effectiveRights(t, s.DB); !slices.Equal(rights, before) {
			t.Errorf("rights: %v, were %v", rights, before)
		}
		for _, role := range []string{"@author", "@assignee"} {
			if _, err := s.DB.Exec(`INSERT INTO project_role_members(project, user_id, role) VALUES ('alpha', 72, ?)`, role); err == nil {
				t.Errorf("a member of %s was stored", role)
			}
		}
	}
	Must(t, MigratePG(ctx, url))
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	defer s.Close()
	check(s)
	MustExec(t, s.DB, `DELETE FROM schema_version WHERE version > `+Itoa(int64(at)))
	Must(t, MigratePG(ctx, url))
	check(s)

	MustExec(t, s.DB, `DELETE FROM users WHERE id = 74`)
	if got := memberRefsStrings(t, s.DB, `SELECT COALESCE(CAST(author_id AS TEXT), '-') FROM tasks WHERE id = 902`); !slices.Equal(got, []string{"-"}) {
		t.Errorf("after the account is deleted: %v", got)
	}
}
