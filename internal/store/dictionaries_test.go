package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

func TestDictionariesHoldTheCodeValues(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()

	got, err := StringList(ctx, s.DB, `SELECT key || '|' || name || '|' || color || '|' || icon FROM issue_types ORDER BY pos`)
	Must(t, err)
	var want []string
	for _, ty := range issue.TaskTypes {
		want = append(want, ty.Key+"|"+ty.Label+"|"+typeStyle[ty.Key].Color+"|"+typeStyle[ty.Key].Body)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("issue_types:\n%v\nwant\n%v", got, want)
	}

	rows, err := s.DB.Query(`SELECT id, key, name, aliases, CAST(is_default AS integer) FROM priorities ORDER BY pos`)
	Must(t, err)
	n := 0
	for rows.Next() {
		var id, def int
		var key, name, raw string
		Must(t, rows.Scan(&id, &key, &name, &raw, &def))
		var aliases []string
		Must(t, json.Unmarshal([]byte(raw), &aliases))
		for _, a := range append(aliases, key) {
			if p, err := issue.ParsePriority(a); err != nil || p != id {
				t.Errorf("priority %q: the code reads %d (%v), the dictionary says %d", a, p, err, id)
			}
		}
		if p, _ := issue.ParsePriority(""); (p == id) != (def == 1) {
			t.Errorf("priority %d: is_default = %d, the code's default is %d", id, def, p)
		}
		if name != i18n.Tr(i18n.DefaultLng, "prio."+key[1:]) {
			t.Errorf("priority %d: name %q", id, name)
		}
		n++
	}
	Must(t, rows.Close())
	if n != 4 {
		t.Errorf("priorities: %d", n)
	}

	for _, typ := range issue.LinkTypes {
		kind, _, _, err := issue.CanonLink(1, typ.Type, 2)
		Must(t, err)
		var have int
		Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM link_types WHERE key = ?`, kind).Scan(&have))
		if (have == 1) != (kind != "parent") {
			t.Errorf("link kind %q: %d rows", kind, have)
		}
	}
}

func TestDictionaryForeignKeys(t *testing.T) {
	s := NewTestStore(t)
	a, b := Mk(t, s, "a"), Mk(t, s, "b")

	refused := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(q, args...); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	link := `INSERT INTO task_links(kind, src, dst, created_at) VALUES (?, ?, ?, '2026-01-01T00:00:00.000Z')`

	refused(`UPDATE tasks SET type = 'spike' WHERE id = ?`, a)
	refused(`UPDATE tasks SET priority = 4 WHERE id = ?`, a)
	refused(link, "mirrors", a, b)
	refused(link, "", a, b)

	MustExec(t, s.DB, `INSERT INTO issue_types(key, name, level, pos) VALUES ('spike', 'Spike', 1, 9)`)
	MustExec(t, s.DB, `INSERT INTO priorities(id, key, name, pos) VALUES (4, 'P4', 'Someday', 4)`)
	MustExec(t, s.DB, `INSERT INTO link_types(key, outward, inward) VALUES ('mirrors', 'mirrors', 'is mirrored by')`)
	MustExec(t, s.DB, `UPDATE tasks SET type = 'spike', priority = 4 WHERE id = ?`, a)
	MustExec(t, s.DB, link, "mirrors", a, b)
	MustExec(t, s.DB, link, "parent", a, b)

	refused(`DELETE FROM issue_types WHERE key = 'spike'`)
	refused(`DELETE FROM priorities WHERE id = 4`)
	refused(`DELETE FROM link_types WHERE key = 'mirrors'`)
}
