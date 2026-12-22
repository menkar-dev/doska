package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// Миграция №34: справочник пользователей. Данные выдуманные.

func directoryRows(t *testing.T, s *Store) map[string][2]string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT author, kind, username FROM users`)
	Must(t, err)
	defer rows.Close()
	out := map[string][2]string{}
	for rows.Next() {
		var a, k, u string
		Must(t, rows.Scan(&a, &k, &u))
		out[a] = [2]string{k, u}
	}
	return out
}

// С v33: у owner и людей появляются вид и подпись, авторы из данных становятся агентами, псевдонимы владельца — нет.
func TestMigration34SeedsDirectory(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v33.db")
	db := MigrateTo(t, path, 33)
	MustExec(t, db, `INSERT INTO users(username, name, role, created_at) VALUES ('owner', 'Owner', 'admin', 'x'), ('alice', 'Алиса', 'member', 'x')`)
	MustExec(t, db, `INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES
		('a', 'a', 'project = x', 'bot-one', 'x', 'x'), ('b', 'b', 'project = x', 'OWNER', 'x', 'x'),
		('c', 'c', 'project = x', 'me', 'x', 'x'), ('d', 'd', 'project = x', 'владелец', 'x', 'x'),
		('e', 'e', 'project = x', 'alice', 'x', 'x')`)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	defer s.Close()
	got := directoryRows(t, s)
	if len(got) != 3 || got[issue.DefaultOwnerAuthor] != [2]string{"owner", "owner"} || got["alice"] != [2]string{"human", "alice"} ||
		got["bot-one"] != [2]string{"agent", AgentUsername("bot-one")} {
		t.Fatalf("справочник после миграции: %v", got)
	}
	if issue.Owner() != issue.DefaultOwnerAuthor {
		t.Fatalf("владелец не из справочника: %q", issue.Owner())
	}
}

// Повторный накат №34 (откат user_version) ничего не ломает и дозаводит агентов: каждое имя из данных — строка.
func TestMigration34RerunResolvesEveryName(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "b.db")
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	ctx := context.Background()
	id := Mk(t, s, "x", func(n *NewTask) { n.Assignee = "bot-one"; n.Author = "bot-two" })
	_, err = s.Comment(ctx, id, "bot-three", "текст")
	Must(t, err)
	_, err = s.Comment(ctx, id, "owner", "владелец пишет")
	Must(t, err)
	MustExec(t, s.DB, `DELETE FROM users WHERE kind = 'agent'`)
	MustExec(t, s.DB, `PRAGMA user_version = 33`)
	Must(t, s.Close())

	s, err = OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	defer s.Close()
	var missing int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM (`+agentNamesSQL+`)`).Scan(&missing))
	if missing != 0 {
		t.Fatalf("имён без строки справочника: %d", missing)
	}
	got := directoryRows(t, s)
	for _, n := range []string{"bot-one", "bot-two", "bot-three"} {
		if got[n][0] != "agent" {
			t.Errorf("%s: %v", n, got[n])
		}
	}
	if got[issue.DefaultOwnerAuthor][0] != "owner" {
		t.Errorf("владелец: %v", got)
	}
}
