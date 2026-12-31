package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Every name and value here is made up.

func defineField(t *testing.T, srv *httptest.Server, def map[string]any) string {
	t.Helper()
	var f struct {
		Key string `json:"key"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/v1/fields", def, 201), &f)
	return f.Key
}

var fieldDefs = []map[string]any{
	{"name": "Env", "type": "select", "options": []map[string]any{{"name": "Prod"}, {"name": "Stage", "color": "#00ff00"}}},
	{"name": "Areas", "type": "multiselect", "options": []map[string]any{{"name": "Api"}, {"name": "Web"}, {"name": "Db"}}},
	{"name": "Note", "type": "text"},
	{"name": "Score", "type": "number", "min": 0, "max": "100"},
	{"name": "Seen", "type": "date"},
	{"name": "Buddy", "type": "user"},
	{"name": "Spec", "type": "link"},
}

func setFields(t *testing.T, srv *httptest.Server, id int64, values map[string]any, code int) string {
	t.Helper()
	return string(call(t, srv, "PATCH", "/api/v1/issues/"+store.Itoa(id), map[string]any{"author": "dev", "fields": values}, code))
}

func customOf(t *testing.T, srv *httptest.Server, id int64) map[string]string {
	t.Helper()
	var d struct {
		Fields map[string]json.RawMessage `json:"fields"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/v1/issues/"+store.Itoa(id), nil, 200), &d)
	out := map[string]string{}
	for k, v := range d.Fields {
		if strings.HasPrefix(k, "cf_") && k != "cf_dor" && k != "cf_dod" {
			out[k] = string(v)
		}
	}
	return out
}

func TestCustomFieldTypes(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, _ := newUser(t, admin, "mia")
	setRole(t, admin, "alpha", mia.ID, "developer")
	for _, d := range fieldDefs {
		admin.want(t, "POST", "/api/v1/fields", d, 201)
	}
	var task struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "T", "project": "alpha"}, 201), &task)
	path := "/api/v1/issues/" + store.Itoa(task.ID)
	set := func(v map[string]any, code int) string {
		return string(admin.want(t, "PATCH", path, map[string]any{"fields": v}, code))
	}
	get := func() map[string]json.RawMessage {
		var d struct {
			Fields map[string]json.RawMessage `json:"fields"`
		}
		json.Unmarshal(admin.want(t, "GET", path, nil, 200), &d)
		return d.Fields
	}
	cases := []struct {
		key  string
		in   any
		want string
		bad  []any
	}{
		{"cf_env", "stage", `"stage"`, []any{"qa", 1, []string{"prod"}}},
		{"cf_areas", []string{"web", "Api", "web"}, `["api","web"]`, []any{"api", []string{"nope"}, 1}},
		{"cf_note", "  hello  ", `"hello"`, []any{1, true, "a\nb", strings.Repeat("x", 2001)}},
		{"cf_score", json.RawMessage(`12.50`), `12.5`, []any{"1e3", "abc", 101, -1, "12345678901234567.5", true}},
		{"cf_seen", "2026-02-28", `"2026-02-28"`, []any{"2026-02-30", "28.02.2026", "2026-02-28T10:00:00Z"}},
		{"cf_buddy", "mia", `"mia"`, []any{"nobody", 3, map[string]any{"id": 1}}},
		{"cf_spec", "https://example.org/a?b=1", `"https://example.org/a?b=1"`, []any{"javascript:alert(1)", "ftp://example.org", "example.org", "https://a b"}},
	}
	for _, c := range cases {
		set(map[string]any{c.key: c.in}, 200)
		if got := string(get()[c.key]); got != c.want {
			t.Errorf("%s: %s, want %s", c.key, got, c.want)
		}
		for _, b := range c.bad {
			body := set(map[string]any{c.key: b}, 400)
			if !strings.Contains(body, c.key) {
				t.Errorf("%s %v: the refusal does not name the field: %s", c.key, b, body)
			}
		}
		if got := string(get()[c.key]); got != c.want {
			t.Errorf("%s: a refused write changed the value to %s", c.key, got)
		}
	}
	for _, c := range cases {
		set(map[string]any{c.key: nil}, 200)
		if _, ok := get()[c.key]; ok {
			t.Errorf("%s is still there after null", c.key)
		}
	}
	if body := set(map[string]any{"cf_nope": "x"}, 400); !strings.Contains(body, "cf_nope") || !strings.Contains(body, "cf_env (select)") {
		t.Errorf("unknown key: %s", body)
	}
	log := string(admin.want(t, "GET", path, nil, 200))
	for _, want := range []string{"Env: — → Stage", "Areas: — → Api, Web", "Score: — → 12.5", "Env: Stage → —"} {
		if !strings.Contains(log, want) {
			t.Errorf("history has no %q", want)
		}
	}
}

func TestCustomFieldDefinitions(t *testing.T) {
	srv, st := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	_, mia := newUser(t, admin, "mia")
	for _, d := range fieldDefs {
		admin.want(t, "POST", "/api/v1/fields", d, 201)
	}
	for _, bad := range []map[string]any{
		{"name": "Status", "type": "text"},
		{"name": "order", "type": "text"},
		{"name": "env", "type": "text", "key": "cf_other"},
		{"name": "X", "type": "text", "key": "cf_env"},
		{"name": "cf_env", "type": "text", "key": "cf_other"},
		{"name": "X", "type": "checklist"},
		{"name": "X", "type": "text", "key": "plain"},
		{"name": "Y", "type": "text", "options": []map[string]any{{"name": "a"}}},
		{"name": "Z", "type": "number", "min": 5, "max": 1},
	} {
		if code, out := admin.do(t, "POST", "/api/v1/fields", bad); code != 400 && code != 409 {
			t.Errorf("%v: %d %s", bad, code, out)
		}
	}
	for name, want := range map[string]string{"Площадка сборки": `"key":"cf_ploschadka_sborki"`, "環境": `"key":"cf_`} {
		if out := string(admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": name, "type": "text"}, 201)); !strings.Contains(out, want) {
			t.Errorf("%s: %s", name, out)
		}
	}
	mia.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Mine", "type": "text"}, 403)
	mia.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"name": "Mine"}, 403)
	mia.want(t, "DELETE", "/api/v1/fields/cf_env", nil, 403)
	mia.want(t, "GET", "/api/v1/fields?archived=1", nil, 403)
	admin.want(t, "PATCH", "/api/v1/fields/cf_dor", map[string]any{"name": "Mine"}, 404)
	admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"type": "text"}, 400)

	var task struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "T", "project": "alpha",
		"fields": map[string]any{"cf_env": "Prod", "cf_note": "Zebra crossing"}}, 201), &task)
	path := "/api/v1/issues/" + store.Itoa(task.ID)
	before := string(admin.want(t, "GET", path, nil, 200))
	if !strings.Contains(before, `"cf_env":"prod"`) {
		t.Fatalf("create: %s", before)
	}
	find := func() string { return string(admin.want(t, "GET", "/api/v1/issues?q=zebra", nil, 200)) }
	if !strings.Contains(find(), `"Zebra crossing"`) {
		t.Errorf("search does not find the text value: %s", find())
	}

	// renaming an option and the field leaves tasks as they were
	admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"name": "Target", "options": []map[string]any{{"id": "prod", "name": "Production"}, {"id": "stage", "name": "Stage"}}}, 200)
	if after := string(admin.want(t, "GET", path, nil, 200)); after != before {
		t.Errorf("a rename touched the task:\n%s\n%s", before, after)
	}
	// an option in use cannot be dropped; an unused one can
	if out := admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"options": []map[string]any{{"id": "stage", "name": "Stage"}}}, 400); !strings.Contains(string(out), "Production") {
		t.Errorf("in use: %s", out)
	}
	admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"options": []map[string]any{{"id": "prod", "name": "Production", "archived": true}}}, 200)
	admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_env": "prod"}}, 200)
	var other struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "U", "project": "alpha"}, 201), &other)
	admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(other.ID), map[string]any{"fields": map[string]any{"cf_env": "prod"}}, 400)

	// archiving hides the field, the value stays
	admin.want(t, "DELETE", "/api/v1/fields/cf_note", nil, 200)
	if got := string(admin.want(t, "GET", path, nil, 200)); strings.Contains(got, `"cf_note"`) {
		t.Errorf("archived field is shown: %s", got)
	}
	if strings.Contains(find(), `"T"`) {
		t.Errorf("search finds the value of an archived field: %s", find())
	}
	if got := string(admin.want(t, "GET", "/api/v1/fields", nil, 200)); strings.Contains(got, `"cf_note"`) || !strings.Contains(got, `"cf_score"`) {
		t.Errorf("registry: %s", got)
	}
	admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_note": "x"}}, 400)
	admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_note": nil}}, 200)
	var raw string
	if err := st.DB.QueryRowContext(context.Background(), `SELECT custom FROM tasks WHERE id = ?`, task.ID).Scan(&raw); err != nil || !strings.Contains(raw, "Zebra crossing") {
		t.Errorf("value lost: %s %v", raw, err)
	}
	admin.want(t, "PATCH", "/api/v1/fields/cf_note", map[string]any{"archived": false}, 200)
	if got := string(admin.want(t, "GET", path, nil, 200)); !strings.Contains(got, "Zebra crossing") {
		t.Errorf("restored: %s", got)
	}
	if !strings.Contains(find(), `"T"`) {
		t.Errorf("search after restore: %s", find())
	}
}

func TestCustomFieldSeenAndOrder(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	for _, name := range []string{"One", "Two", "Three"} {
		admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": name, "type": "select", "options": []map[string]any{{"name": "a"}}}, 201)
	}
	seen := map[string]any{"name": "One", "options": []map[string]any{{"id": "a", "name": "a"}}}
	admin.want(t, "PATCH", "/api/v1/fields/cf_one", map[string]any{"options": []map[string]any{{"id": "a", "name": "a"}, {"name": "b"}}}, 200)
	body := admin.want(t, "PATCH", "/api/v1/fields/cf_one", map[string]any{"options": []map[string]any{{"id": "a", "name": "z"}}, "if_seen": seen}, 409)
	if !strings.Contains(string(body), "err.conflict.seen") {
		t.Errorf("stale definition: %s", body)
	}
	admin.want(t, "PATCH", "/api/v1/fields/cf_one", map[string]any{"name": "First", "if_seen": map[string]any{"name": "One"}}, 200)

	admin.want(t, "PUT", "/api/v1/fields/order", map[string]any{"keys": []string{"cf_three", "cf_one"}}, 200)
	var list struct {
		Items []struct {
			Key string
			Pos int
		}
	}
	json.Unmarshal(admin.want(t, "GET", "/api/v1/fields", nil, 200), &list)
	got := map[string]int{}
	for _, f := range list.Items {
		got[f.Key] = f.Pos
	}
	if got["cf_three"] != 1 || got["cf_one"] != 2 || got["cf_two"] != 3 {
		t.Errorf("order: %v", got)
	}
	admin.want(t, "PUT", "/api/v1/fields/order", map[string]any{"keys": []string{"cf_none"}}, 404)
}

func TestCustomFieldWrites(t *testing.T) {
	_, srv := checklistBoard(t)
	for _, d := range fieldDefs {
		defineField(t, srv, d)
	}
	call(t, srv, "PUT", "/api/v1/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "none"}}, 200)
	id := newTaskIn(t, srv, "alpha")
	patchList(t, srv, id, "cf_dod", dodAdd, 200)

	stale := string(rawTask(t, srv, id)["updated_at"])
	setFields(t, srv, id, map[string]any{"cf_note": "one"}, 200)
	call(t, srv, "PATCH", "/api/v1/issues/"+store.Itoa(id), map[string]any{"if_updated_at": strings.Trim(stale, `"`), "fields": map[string]any{"cf_note": "two"}}, 409)

	var wg sync.WaitGroup
	for i, v := range []map[string]any{{"cf_env": "prod"}, {"cf_score": 7}, {"cf_seen": "2026-01-02"}, {"cf_buddy": nil, "cf_spec": "http://example.org"}, {"cf_areas": []string{"db"}}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			call(t, srv, "PATCH", "/api/v1/issues/"+store.Itoa(id), map[string]any{"author": fmt.Sprint("dev", i), "fields": v}, 200)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		patchList(t, srv, id, "cf_dod", map[string]any{"add": []map[string]any{{"text": "third"}}}, 200)
	}()
	wg.Wait()
	got := customOf(t, srv, id)
	for _, k := range []string{"cf_note", "cf_env", "cf_score", "cf_seen", "cf_spec", "cf_areas"} {
		if got[k] == "" {
			t.Errorf("%s lost: %v", k, got)
		}
	}
	if b := blockOf(t, srv, id, "cf_dod"); b == nil || len(b.Items) != 3 {
		t.Errorf("checklist: %+v", b)
	}

	// bulk goes through the same validator, all or nothing
	other := newTaskIn(t, srv, "beta")
	ids := []int64{id, other}
	call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": ids, "fields": map[string]any{"cf_env": "nope"}}, 400)
	call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": ids, "fields": map[string]any{"cf_env": "stage"}}, 200)
	if customOf(t, srv, other)["cf_env"] != `"stage"` {
		t.Errorf("bulk: %v", customOf(t, srv, other))
	}
	call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "bad", "project": "alpha", "fields": map[string]any{"cf_score": "x"}}, 400)
}

func TestCustomFieldsMCP(t *testing.T) {
	srv := newTestServer(t)
	defineField(t, srv, map[string]any{"name": "Score", "type": "number"})
	defineField(t, srv, map[string]any{"name": "Env", "type": "select", "options": []map[string]any{{"name": "Prod"}}})
	call := func(name string, args string) string {
		t.Helper()
		ok, out := mcpTool(t, srv, "", name, mustArgs(t, args))
		if !ok {
			t.Fatalf("%s %s: %s", name, args, out)
		}
		return out
	}
	call("create_task", `{"author":"dev","title":"M","project":"infra","fields":{"cf_score":123456789.012345,"cf_env":"prod"}}`)
	if out := call("get_task", `{"id":1}`); !strings.Contains(out, "123456789.012345") || !strings.Contains(out, `"cf_env": "prod"`) && !strings.Contains(out, `"cf_env":"prod"`) {
		t.Errorf("get_task: %s", out)
	}
	if out := call("update_task", `{"author":"dev","id":1,"fields":{"cf_score":0.1,"cf_env":""}}`); !strings.Contains(out, "fields") {
		t.Errorf("update_task: %s", out)
	}
	if out := call("get_task", `{"id":1}`); !strings.Contains(out, "0.1") || strings.Contains(out, "cf_env") {
		t.Errorf("get_task after: %s", out)
	}
	call("bulk_update", `{"author":"dev","ids":[1],"fields":{"cf_env":"prod"}}`)
	if out := call("get_fields", `{}`); !strings.Contains(out, "cf_score") || !strings.Contains(out, "prod") {
		t.Errorf("get_fields: %s", out)
	}
	if ok, out := mcpTool(t, srv, "", "update_task", mustArgs(t, `{"author":"dev","id":1,"fields":{"cf_score":"x"}}`)); ok {
		t.Errorf("accepted: %s", out)
	}
}

func mustArgs(t *testing.T, s string) map[string]any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCustomFieldRightsAndNotifications(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	miaUser, mia := newUser(t, admin, "mia")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Note", "type": "text"}, 201)
	setRole(t, admin, "alpha", miaUser.ID, "developer")
	var a, b struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "A", "project": "alpha"}, 201), &a)
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "B", "project": "beta", "fields": map[string]any{"cf_note": "secret-word"}}, 201), &b)
	pa, pb := "/api/v1/issues/"+store.Itoa(a.ID), "/api/v1/issues/"+store.Itoa(b.ID)

	mia.want(t, "POST", pa+"/watch", map[string]any{"watch": true}, 200)
	admin.want(t, "PATCH", pa, map[string]any{"fields": map[string]any{"cf_note": "for the watcher"}}, 200)
	if got := string(mia.want(t, "GET", "/api/v1/notifications", nil, 200)); !strings.Contains(got, "for the watcher") {
		t.Errorf("no notification: %s", got)
	}

	mia.want(t, "PATCH", pa, map[string]any{"fields": map[string]any{"cf_note": "mine"}}, 200)
	mia.want(t, "PATCH", pb, map[string]any{"fields": map[string]any{"cf_note": "x"}}, 404)
	if got := string(mia.want(t, "GET", "/api/v1/issues?q=secret-word", nil, 200)); strings.Contains(got, "secret-word") {
		t.Errorf("a foreign value leaked: %s", got)
	}
	setRole(t, admin, "alpha", miaUser.ID, "viewer")
	mia.want(t, "PATCH", pa, map[string]any{"fields": map[string]any{"cf_note": "viewer"}}, 403)
}

type fieldCard struct {
	ID, SprintID int64
	Key          string
	UpdatedAt    string `json:"updated_at"`
	Truncated    bool
	Fields       map[string]json.RawMessage
}

func newCard(t *testing.T, s *sess, project string, fields map[string]any) fieldCard {
	t.Helper()
	var c fieldCard
	store.Must(t, json.Unmarshal(s.want(t, "POST", "/api/v1/issues", map[string]any{"title": "T", "project": project, "fields": fields}, 201), &c))
	return c
}

func (c fieldCard) path() string { return "/api/v1/issues/" + store.Itoa(c.ID) }

func (c fieldCard) again(t *testing.T, s *sess) (out fieldCard) {
	t.Helper()
	store.Must(t, json.Unmarshal(s.want(t, "GET", c.path(), nil, 200), &out))
	return out
}

func TestCustomUserFieldTakesMembersOnly(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, miaS := newUser(t, admin, "mia")
	zed, _ := newUser(t, admin, "zed")
	pat, _ := newUser(t, admin, "pat")
	for id, name := range map[int64]string{mia.ID: "Mia Fern", zed.ID: "Zed Moss", pat.ID: "Pat Reed"} {
		admin.want(t, "PATCH", "/api/v1/users/"+store.Itoa(id), map[string]any{"name": name}, 200)
	}
	setRole(t, admin, "alpha", mia.ID, "developer")
	setRole(t, admin, "beta", zed.ID, "developer")
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": "Ops", "members": []int64{pat.ID}}, 201)
	admin.want(t, "PUT", "/api/v1/projects/alpha/access/members", map[string]any{"subject_kind": "group", "subject": "ops", "role": "viewer"}, 200)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Buddy", "type": "user"}, 201)
	c := newCard(t, admin, "alpha", nil)
	set := func(who string, code int) string {
		return string(miaS.want(t, "PATCH", c.path(), map[string]any{"fields": map[string]any{"cf_buddy": who}}, code))
	}
	for in, want := range map[string]string{"mia": "mia", "mia fern": "mia", "me": "mia", "Pat Reed": "pat"} {
		set(in, 200)
		if got := string(c.again(t, admin).Fields["cf_buddy"]); got != `"`+want+`"` {
			t.Errorf("%s: %s", in, got)
		}
		set("", 200)
	}
	// somebody of another project and nobody at all get one answer
	none := set("quux", 400)
	for _, who := range []string{"zed", "Zed Moss"} {
		if got := set(who, 400); got != strings.ReplaceAll(none, "quux", who) {
			t.Errorf("%s: %s, for nobody %s", who, got, none)
		}
	}
	// two of one name: no guess
	admin.want(t, "PATCH", "/api/v1/users/"+store.Itoa(pat.ID), map[string]any{"name": "Mia Fern"}, 200)
	set("Mia Fern", 400)
	// a person who left stays in the value, and is not taken anew
	set("pat", 200)
	admin.want(t, "PATCH", "/api/v1/users/"+store.Itoa(pat.ID), map[string]any{"disabled": true}, 200)
	set("pat", 200)
	set("mia", 200)
	set("pat", 400)

	// a move takes along only a person the new project knows
	if out := string(admin.want(t, "PATCH", c.path(), map[string]any{"project": "beta", "fields": map[string]any{"cf_buddy": "mia"}}, 400)); !strings.Contains(out, "cf_buddy") {
		t.Errorf("a stranger on a move: %s", out)
	}
	admin.want(t, "PATCH", c.path(), map[string]any{"project": "beta"}, 200)
	if got := string(c.again(t, admin).Fields["cf_buddy"]); got != "" {
		t.Errorf("after the move: %s", got)
	}
	if log := string(admin.want(t, "GET", c.path(), nil, 200)); !strings.Contains(log, "Buddy: mia → —") {
		t.Errorf("history: %s", log)
	}
	admin.want(t, "PATCH", c.path(), map[string]any{"fields": map[string]any{"cf_buddy": "zed"}}, 200)
	setRole(t, admin, "alpha", zed.ID, "viewer")
	admin.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{c.ID}, "project": "alpha"}, 400)
	admin.want(t, "PATCH", c.path(), map[string]any{"project": "alpha"}, 200)
	if got := string(c.again(t, admin).Fields["cf_buddy"]); got != `"zed"` {
		t.Errorf("a member of both projects: %s", got)
	}
}

func TestBulkReadsDefinitionsOnce(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Note", "type": "text"}, 201)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Buddy", "type": "user"}, 201)
	var ids []int64
	for range 30 {
		ids = append(ids, newCard(t, admin, "alpha", map[string]any{"cf_note": "start"}).ID)
	}
	mia, _ := newUser(t, admin, "mia")
	setRole(t, admin, "alpha", mia.ID, "developer")
	bulk := func(n int, body map[string]any) int64 {
		body["ids"] = ids[:n]
		done := store.CountQueries()
		admin.want(t, "POST", "/api/v1/issues/bulk", body, 200)
		return done()
	}
	// the same edit of a system field is the measure: what custom ones add must not grow with the batch
	few := bulk(5, map[string]any{"fields": map[string]any{"cf_note": "a", "cf_buddy": "mia"}}) - 2*bulk(5, map[string]any{"priority": "P1"})
	many := bulk(30, map[string]any{"fields": map[string]any{"cf_note": "b", "cf_buddy": nil}})
	two := bulk(30, map[string]any{"priority": "P3", "estimate": 3})
	t.Logf("5 issues: %d over twice the plain edit; 30 issues: %d, two system fields %d", few, many, two)
	if many > two+3 {
		t.Errorf("30 issues: %d queries, two system fields take %d", many, two)
	}
}

func TestListsCutLongValues(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	for _, d := range []map[string]any{{"name": "Note", "type": "text", "multiline": true}, {"name": "Seen", "type": "date"}, {"name": "Spec", "type": "link"}} {
		admin.want(t, "POST", "/api/v1/fields", d, 201)
	}
	long := strings.Repeat("ж", 9000)
	c := newCard(t, admin, "alpha", map[string]any{"cf_note": long, "cf_seen": "2026-02-28", "cf_spec": "https://example.org/a"})
	var page struct{ Items []fieldCard }
	list := func(query string) fieldCard {
		page.Items = nil
		store.Must(t, json.Unmarshal(admin.want(t, "GET", "/api/v1/issues?"+query, nil, 200), &page))
		if len(page.Items) != 1 {
			t.Fatalf("%s: %d issues", query, len(page.Items))
		}
		return page.Items[0]
	}
	for _, q := range []string{"max_text=5", "max_text=5&fields=fields"} {
		got := list(q)
		if string(got.Fields["cf_note"]) != `"жжжжж"` || !got.Truncated {
			t.Errorf("%s: %s, truncated %v", q, got.Fields["cf_note"], got.Truncated)
		}
		// half a date or a link is no value
		if string(got.Fields["cf_seen"]) != `"2026-02-28"` || string(got.Fields["cf_spec"]) != `"https://example.org/a"` {
			t.Errorf("%s: %v", q, got.Fields)
		}
	}
	if got := list("max_text=5&fields=title"); got.Truncated || got.Fields != nil {
		t.Errorf("without the fields: %+v", got)
	}
	if got := c.again(t, admin); string(got.Fields["cf_note"]) != `"`+long+`"` || got.Truncated {
		t.Errorf("the issue itself: %d bytes, truncated %v", len(got.Fields["cf_note"]), got.Truncated)
	}
}

func TestUndoMoveAndCustomFields(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Note", "type": "text"}, 201)
	admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201)
	c := newCard(t, admin, "alpha", map[string]any{"cf_note": "kept"})
	undo := func(code int) string {
		return string(admin.want(t, "POST", "/api/v1/issues/undo-move", map[string]any{"ids": []int64{c.ID},
			"if_updated_at": map[string]string{store.Itoa(c.ID): c.again(t, admin).UpdatedAt}}, code))
	}
	admin.want(t, "PATCH", c.path(), map[string]any{"sprint": "S1"}, 200)
	undo(200)
	if got := string(c.again(t, admin).Fields["cf_note"]); got != `"kept"` {
		t.Errorf("after the undo: %s", got)
	}
	admin.want(t, "PATCH", c.path(), map[string]any{"sprint": "S1"}, 200)
	admin.want(t, "PATCH", c.path(), map[string]any{"fields": map[string]any{"cf_note": "later"}}, 200)
	undo(409)
}

func TestFieldNamesAreEscaped(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	const evil = `<img src=x onerror=alert(1)>`
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": evil, "key": "cf_evil", "type": "select",
		"options": []map[string]any{{"name": `"><script>a</script>`}}}, 201)
	c := newCard(t, admin, "alpha", map[string]any{"cf_evil": `"><script>a</script>`})
	admin.want(t, "PATCH", c.path(), map[string]any{"fields": map[string]any{"cf_evil": nil}}, 200)
	for _, page := range []string{"/browse/" + c.Key, "/", "/activity", "/settings", "/settings?tab=audit"} {
		code, out := admin.do(t, "GET", page, nil)
		if code >= 500 || strings.Contains(string(out), "<img src=x") || strings.Contains(string(out), "<script>a") {
			t.Errorf("%s: %d, markup of a field name", page, code)
		}
		if strings.HasPrefix(page, "/browse") && !strings.Contains(string(out), "&lt;img src=x") {
			t.Errorf("the history of the issue does not show the name")
		}
	}
}

func TestRulesSeeCustomValues(t *testing.T) {
	e := newExtEnv(t)
	e.owner.want(t, "POST", "/api/v1/fields", fieldDefs[0], 201)
	e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201)
	e.install(t, "env", "1.0.0", `if e.issue.fields.cf_env ~= "prod" then return doska.refuse("No env") end`)
	e.use(t, "env", "infra", true)
	create := func(env string, code int) {
		e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "T", "project": "infra", "sprint": "S1", "fields": map[string]any{"cf_env": env}}, code)
	}
	create("stage", 400)
	create("Prod", 201)
	id := e.card(t, "later")
	e.move(t, id, "in_progress", false, 400)
	// the value and the move in one request
	e.owner.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(id), map[string]any{"status": "in_progress", "fields": map[string]any{"cf_env": "prod"}}, 200)
}
