package store

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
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

	labels := map[string][2]string{}
	for _, typ := range issue.LinkTypes {
		kind, src, _, err := issue.CanonLink(1, typ.Type, 2)
		Must(t, err)
		l := labels[kind]
		if _, _, both := issue.LinkDependent(1, typ.Type, 2); both {
			l = [2]string{typ.Label, typ.Label}
		} else if src == 1 {
			l[0] = typ.Label
		} else {
			l[1] = typ.Label
		}
		labels[kind] = l
	}
	delete(labels, "parent")
	// symmetric, acyclic, blocking, no_mutual: what AddLink does with the kind
	flags := map[string]string{"blocks": "0110", "relates_to": "1000", "duplicates": "0001"}
	want = nil
	for _, kind := range slices.Sorted(maps.Keys(labels)) {
		want = append(want, kind+"|"+labels[kind][0]+"|"+labels[kind][1]+"|"+flags[kind])
	}
	got, err = StringList(ctx, s.DB, `SELECT key || '|' || outward || '|' || inward || '|' || "symmetric"::int || acyclic::int || blocking::int || no_mutual::int
		FROM link_types ORDER BY key`)
	Must(t, err)
	if !slices.Equal(got, want) {
		t.Errorf("link_types:\n%v\nwant\n%v", got, want)
	}

	got, err = StringList(ctx, s.DB, `SELECT key || level FROM issue_types ORDER BY pos`)
	Must(t, err)
	if want := []string{"task1", "bug1", "story1", "epic2", "subtask0"}; !slices.Equal(got, want) {
		t.Errorf("levels %v, want %v", got, want)
	}
	css, err := os.ReadFile("../web/web/static/style.css")
	Must(t, err)
	got, err = StringList(ctx, s.DB, `SELECT '--' || lower(key) || ': ' || color || ';' FROM priorities WHERE color <> '' ORDER BY pos`)
	Must(t, err)
	if len(got) != 2 {
		t.Errorf("coloured priorities: %v", got)
	}
	for _, c := range got {
		if !strings.Contains(string(css), c) {
			t.Errorf("style.css has no %q", c)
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
