package web

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Every name and value here is made up.

func newIssueIn(t *testing.T, s *sess, project string, fields map[string]any) int64 {
	t.Helper()
	body := map[string]any{"title": "Order the desks", "project": project}
	if fields != nil {
		body["fields"] = fields
	}
	return writtenID(t, s.want(t, "POST", "/api/v1/issues", body, 201))
}

func storedCustom(t *testing.T, st *store.Store, id int64) string {
	t.Helper()
	var raw string
	store.Must(t, st.DB.QueryRow(`SELECT custom::text FROM tasks WHERE id = ?`, id).Scan(&raw))
	return raw
}

func TestFieldDeleteForever(t *testing.T) {
	srv, st := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	miaUser, mia := newUser(t, admin, "mia")
	setRole(t, admin, "alpha", miaUser.ID, "developer")
	options := []map[string]any{{"name": "Android"}, {"name": "Web"}}
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Platform", "type": "select", "options": options}, 201)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Build", "type": "text"}, 201)
	admin.want(t, "PUT", "/api/v1/field-config?type=task", map[string]any{"fields": []any{map[string]any{"key": "cf_platform"}, map[string]any{"key": "cf_build"}}}, 200)

	set := map[string]any{"cf_platform": "web", "cf_build": "2.5"}
	open, done, gone := newIssueIn(t, admin, "alpha", set), newIssueIn(t, admin, "alpha", set), newIssueIn(t, admin, "beta", set)
	bare := newIssueIn(t, admin, "alpha", nil)
	admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(open), map[string]any{"fields": map[string]any{"cf_platform": "android"}}, 200)
	admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(done), map[string]any{"status": "done", "ack_warnings": true}, 200)
	admin.want(t, "POST", "/api/v1/projects/beta/archive", map[string]any{"confirm": true}, 200)
	admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "On the web", "jql": "cf_platform = web"}, 201)

	del := "/api/v1/fields/cf_platform?forever=1"
	refused := func(s *sess, path string, code int, key string) {
		t.Helper()
		var e struct{ Code, Error string }
		store.Must(t, json.Unmarshal(s.want(t, "DELETE", path, nil, code), &e))
		if key != "" && e.Code != key {
			t.Errorf("DELETE %s: %s %q, want %s", path, e.Code, e.Error, key)
		}
	}
	refused(admin, del, 409, "err.conflict.field_in_use")
	admin.want(t, "DELETE", "/api/v1/fields/cf_platform", nil, 200)
	refused(mia, del, 403, "")
	for _, key := range []string{"cf_dor", "cf_dod", "title", "cf_nobody"} {
		refused(admin, "/api/v1/fields/"+key+"?forever=1", 404, "err.nf.field")
	}

	// what the window did not tell of is not deleted
	refused(admin, "/api/v1/fields/cf_platform?forever=true", 400, "err.field.forever")
	refused(admin, del+"&type=select", 400, "err.field.seen")
	refused(admin, del+"&type=multiselect&issues=3", 409, "err.conflict.field_stale")
	refused(admin, del+"&type=select&issues=2", 409, "err.conflict.field_stale")
	if n := strings.Count(string(admin.want(t, "GET", "/api/v1/issues/"+store.Itoa(open), nil, 200)), "2.5"); n == 0 {
		t.Error("a refused deletion touched the issue")
	}

	// the name and the key are said to be an archived field's
	for _, c := range []struct{ body, code string }{
		{`{"name":"platform","type":"multiselect"}`, "err.conflict.field_name_archived"},
		{`{"name":"Target","key":"cf_platform","type":"text"}`, "err.conflict.field_key_archived"},
		{`{"name":"Platform","key":"cf_target","type":"text"}`, "err.conflict.field_name_archived"},
		{`{"name":"Build","type":"text"}`, "err.conflict.field_exists"},
	} {
		var body map[string]any
		store.Must(t, json.Unmarshal([]byte(c.body), &body))
		if out := string(admin.want(t, "POST", "/api/v1/fields", body, 409)); !strings.Contains(out, `"`+c.code+`"`) {
			t.Errorf("%s: %s, want %s", c.body, out, c.code)
		}
	}

	// a failure in the last step removes nothing
	for _, q := range []string{
		`CREATE FUNCTION refuse_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`,
		`CREATE TRIGGER refuse_delete BEFORE DELETE ON fields FOR EACH ROW EXECUTE FUNCTION refuse_delete()`,
	} {
		_, err := st.DB.Exec(q)
		store.Must(t, err)
	}
	admin.want(t, "DELETE", del, nil, 500)
	count := func(q string) (n int) {
		t.Helper()
		store.Must(t, st.DB.QueryRow(q).Scan(&n))
		return n
	}
	lines := `SELECT count(*) FROM entries WHERE strpos(args, '"cf_platform"') > 0`
	screens := `SELECT count(*) FROM field_config WHERE field = 'cf_platform'`
	if got := storedCustom(t, st, open); !strings.Contains(got, "cf_platform") || count(lines) == 0 || count(screens) != 1 {
		t.Errorf("after a failed delete: %s, lines %d, screens %d", got, count(lines), count(screens))
	}
	_, err := st.DB.Exec(`DROP TRIGGER refuse_delete ON fields`)
	store.Must(t, err)

	stamp := count(`SELECT count(*) FROM tasks WHERE updated_at > created_at`)
	before := count(`SELECT count(*) FROM entries`)
	var out struct{ Issues int }
	store.Must(t, json.Unmarshal(admin.want(t, "DELETE", del, nil, 200), &out))
	if out.Issues != 3 {
		t.Errorf("issues: %d, want 3", out.Issues)
	}
	for _, id := range []int64{open, done, gone} {
		if got := storedCustom(t, st, id); strings.Contains(got, "cf_platform") || !strings.Contains(got, `"cf_build": "2.5"`) {
			t.Errorf("issue %d: %s", id, got)
		}
	}
	if count(screens) != 0 || count(lines) != 0 || count(`SELECT count(*) FROM entries`) != before {
		t.Errorf("screens %d, lines by key %d", count(screens), count(lines))
	}
	if got := count(`SELECT count(*) FROM tasks WHERE updated_at > created_at`); got != stamp {
		t.Errorf("issues marked as changed: %d, was %d", got, stamp)
	}
	refused(admin, del, 404, "err.nf.field")
	audit := string(admin.want(t, "GET", "/api/v1/audit", nil, 200))
	if !strings.Contains(audit, "Field «Platform» (cf_platform) deleted for good, issues that lost a value: 3") {
		t.Errorf("audit: %s", audit)
	}

	key := ""
	var d struct{ Key string }
	store.Must(t, json.Unmarshal(admin.want(t, "GET", "/api/v1/issues/"+store.Itoa(open), nil, 200), &d))
	key = d.Key
	for _, path := range []string{"/", "/?group=cf_platform", "/backlog?group=cf_platform", "/search?jql=" + url.QueryEscape("project = alpha"),
		"/search?jql=" + url.QueryEscape("cf_platform = web"), "/settings/workspace", "/settings/projects/alpha", "/browse/" + key, "/activity"} {
		admin.want(t, "GET", path, nil, 200)
	}

	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Platform", "type": "multiselect", "options": options}, 201)
	for _, id := range []int64{open, done, bare} {
		if out := string(admin.want(t, "GET", "/api/v1/issues/"+store.Itoa(id), nil, 200)); strings.Contains(out, `"cf_platform":`) {
			t.Errorf("issue %d starts with a value: %s", id, out)
		}
	}
}

func TestFieldDeleteKeepsHistoryHidden(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	bobUser, bob := newUser(t, admin, "bob")
	setRole(t, admin, "beta", bobUser.ID, "developer")
	field := func(name string, projects ...string) {
		t.Helper()
		body := map[string]any{"name": name, "type": "text"}
		if len(projects) > 0 {
			body["projects"] = projects
		}
		admin.want(t, "POST", "/api/v1/fields", body, 201)
	}
	field("Quayside", "alpha")
	field("Harbour")
	field("Jetty", "alpha", "beta")
	a := newIssueIn(t, admin, "alpha", nil)
	path := "/api/v1/issues/" + store.Itoa(a)
	write := func(values map[string]any) {
		t.Helper()
		admin.want(t, "PATCH", path, map[string]any{"fields": values}, 200)
	}
	// two fields at once are one joined line
	write(map[string]any{"cf_quayside": "hiddenword", "cf_harbour": "openword"})
	write(map[string]any{"cf_jetty": "sharedword"})
	write(map[string]any{"cf_quayside": "secondhidden"})
	admin.want(t, "PATCH", path, map[string]any{"project": "beta"}, 200)
	bob.want(t, "POST", path+"/watch", map[string]any{}, 200)
	var d struct{ Key string }
	store.Must(t, json.Unmarshal(admin.want(t, "GET", path, nil, 200), &d))

	check := func(when string, shown, hidden []string) {
		t.Helper()
		var seen strings.Builder
		for _, q := range []string{path, "/api/v1/activity", "/api/v1/notifications", "/browse/" + d.Key, "/activity", "/inbox"} {
			out := string(bob.want(t, "GET", q, nil, 200))
			for _, word := range hidden {
				if strings.Contains(out, word) {
					t.Errorf("%s: %s names %q", when, q, word)
				}
			}
			seen.WriteString(out)
		}
		for _, word := range shown {
			if !strings.Contains(seen.String(), word) {
				t.Errorf("%s: %q is not seen", when, word)
			}
		}
	}
	secret := []string{"hiddenword", "secondhidden", "Quayside"}
	// a joined line with a hidden field is hidden whole
	open := []string{"sharedword"}
	check("before", open, secret)
	for _, key := range []string{"cf_quayside", "cf_harbour", "cf_jetty"} {
		admin.want(t, "DELETE", "/api/v1/fields/"+key, nil, 200)
		admin.want(t, "DELETE", "/api/v1/fields/"+key+"?forever=1", nil, 200)
	}
	check("deleted", open, secret)
	// the administrator reads all of it still
	all := string(admin.want(t, "GET", "/api/v1/activity", nil, 200))
	for _, word := range []string{"hiddenword", "openword", "sharedword", "secondhidden"} {
		if !strings.Contains(all, word) {
			t.Errorf("history lost %q", word)
		}
	}

	// new fields under the old keys: of all projects over the hidden one, of a hidden project over the seen one
	field("Quayside")
	field("Jetty", "alpha")
	check("keys taken again", open, []string{"hiddenword", "secondhidden"})

	// a project made again with the key opens nothing
	admin.want(t, "DELETE", "/api/v1/projects/alpha?delete_tasks=1", nil, 200)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "alpha", "name": "Alpha"}, 201)
	setRole(t, admin, "alpha", bobUser.ID, "developer")
	check("project made again", open, []string{"hiddenword", "secondhidden"})
}
