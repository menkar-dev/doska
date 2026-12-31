package web

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Every name and value here is made up.

type screenField struct {
	Key      string `json:"key"`
	OnCreate bool   `json:"on_create"`
	OnView   bool   `json:"on_view"`
	Required bool   `json:"required"`
	Source   string `json:"source"`
}

type screenJSON struct {
	Own    bool          `json:"own"`
	Fields []screenField `json:"fields"`
}

func TestFieldConfigREST(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	var made struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "T", "project": "alpha"}, 201), &made)
	path := "/api/v1/issues/" + store.Itoa(made.ID)
	if body := string(admin.want(t, "GET", path, nil, 200)); strings.Contains(body, `"screen"`) {
		t.Errorf("an unconfigured board answers as before: %s", body)
	}
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Env", "type": "text"}, 201)
	admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_env": "prod"}}, 200)

	var s screenJSON
	json.Unmarshal(admin.want(t, "GET", "/api/v1/field-config?project=alpha&type=task", nil, 200), &s)
	i := slices.IndexFunc(s.Fields, func(f screenField) bool { return f.Key == "cf_env" })
	if s.Own || i < 0 || !s.Fields[i].OnView || s.Fields[i].OnCreate || s.Fields[i].Source != "builtin" {
		t.Fatalf("%+v", s)
	}

	for _, bad := range []struct {
		field map[string]any
		say   string
	}{
		{map[string]any{"key": "title", "on_view": false}, "title"},
		{map[string]any{"key": "status", "required": false}, "status"},
		{map[string]any{"key": "project", "on_create": false}, "project"},
		{map[string]any{"key": "type", "on_view": false}, "type"},
		{map[string]any{"key": "watchers", "required": true}, "watchers"},
		{map[string]any{"key": "start_date", "on_create": true}, "start_date"},
		{map[string]any{"key": "due", "required": true, "on_create": false}, "due"},
		{map[string]any{"key": "cf_nope"}, "cf_nope"},
	} {
		body := string(admin.want(t, "PUT", "/api/v1/field-config?project=alpha", map[string]any{"fields": []any{bad.field}}, 400))
		if !strings.Contains(body, bad.say) {
			t.Errorf("%v: %s", bad.field, body)
		}
	}
	admin.want(t, "GET", "/api/v1/field-config?project=nope", nil, 404)

	// hidden for one type: omitted and refused there, kept for when it is back
	admin.want(t, "PUT", "/api/v1/field-config?type=task", map[string]any{"fields": []any{
		map[string]any{"key": "cf_env", "on_view": false, "on_create": false},
		map[string]any{"key": "value", "on_view": false, "on_create": false},
	}}, 200)
	body := string(admin.want(t, "GET", path, nil, 200))
	if strings.Contains(body, `"prod"`) {
		t.Errorf("a hidden value is given out: %s", body)
	}
	if body := string(admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_env": "x"}}, 400)); !strings.Contains(body, "cf_env") {
		t.Errorf("%s", body)
	}
	var seen struct {
		Screen []string `json:"screen"`
	}
	json.Unmarshal([]byte(body), &seen)
	keys := seen.Screen
	if slices.Contains(keys, "value") || slices.Contains(keys, "cf_env") || !slices.Contains(keys, "status") {
		t.Errorf("screen: %v", keys)
	}
	admin.want(t, "PUT", "/api/v1/field-config?type=task", map[string]any{"fields": []any{}}, 200)
	if body := string(admin.want(t, "GET", path, nil, 200)); !strings.Contains(body, `"prod"`) {
		t.Errorf("the value is gone: %s", body)
	}
}

// A required field refuses a create without it and an edit that empties it, over REST, bulk and MCP.
func TestRequiredFields(t *testing.T) {
	srv := newTestServer(t)
	defineField(t, srv, map[string]any{"name": "Env", "type": "text"})
	var old struct{ ID int64 }
	json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "Old", "project": "infra"}, 201), &old)
	call(t, srv, "PUT", "/api/v1/field-config?project=infra", map[string]any{"author": "dev", "fields": []any{
		map[string]any{"key": "cf_env", "required": true},
		map[string]any{"key": "due", "required": true},
		map[string]any{"key": "tags", "required": true}}}, 200)

	body := map[string]any{"title": "T", "project": "infra"}
	for _, step := range []struct {
		key string
		v   any
	}{{"due", "2026-03-01"}, {"tags", []string{"demo"}}, {"cf_env", "prod"}} {
		got := string(call(t, srv, "POST", "/api/v1/issues", body, 400))
		if !strings.Contains(got, step.key) {
			t.Errorf("without %s: %s", step.key, got)
		}
		if step.key == "cf_env" {
			body["fields"] = map[string]any{step.key: step.v}
		} else {
			body[step.key] = step.v
		}
		if step.key == "tags" {
			body["create_labels"] = true
		}
	}
	var made struct{ ID int64 }
	json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", body, 201), &made)
	path := "/api/v1/issues/" + store.Itoa(made.ID)

	// an issue that never had them is edited as before
	call(t, srv, "PATCH", "/api/v1/issues/"+store.Itoa(old.ID), map[string]any{"title": "Renamed"}, 200)
	for key, patch := range map[string]map[string]any{
		"due":    {"due": ""},
		"tags":   {"tags": []string{}},
		"cf_env": {"fields": map[string]any{"cf_env": nil}},
	} {
		got := string(call(t, srv, "PATCH", path, patch, 400))
		if !strings.Contains(got, key) {
			t.Errorf("clearing %s: %s", key, got)
		}
		if key == "due" {
			continue // not a field of a bulk edit
		}
		got = string(call(t, srv, "POST", "/api/v1/issues/bulk", bulkOf(made.ID, patch), 400))
		if !strings.Contains(got, key) || !strings.Contains(got, "required") {
			t.Errorf("bulk clearing %s: %s", key, got)
		}
	}
	ok, got := mcpTool(t, srv, "", "update_task", map[string]any{"author": "dev", "id": made.ID, "fields": map[string]any{"cf_env": ""}})
	if ok || !strings.Contains(got, "cf_env") || !strings.Contains(got, "required") {
		t.Errorf("MCP: %s", got)
	}
}

func bulkOf(id int64, patch map[string]any) map[string]any {
	out := map[string]any{"ids": []int64{id}, "author": "dev"}
	for k, v := range patch {
		switch k {
		case "tags":
			out["remove_labels"] = []string{"demo"}
		default:
			out[k] = v
		}
	}
	return out
}

// The settings section is for the administer right of a full project only.
func TestProjectSettingsFieldsSection(t *testing.T) {
	srv, st := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "easy", "mode": "simple"}, 201)
	mia, err := st.CreateUser(context.Background(), store.UserInput{Username: "mia", Password: "mia-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	admin.want(t, "PUT", "/api/v1/projects/alpha/access/members", map[string]any{"subject_kind": "user", "subject": store.Itoa(mia.ID), "role": "developer"}, 200)

	if body := string(admin.want(t, "GET", "/settings/projects/alpha", nil, 200)); !strings.Contains(body, `data-field-screen="{`) || !strings.Contains(body, `href="#fields"`) {
		t.Errorf("no section for a full project")
	}
	if body := string(admin.want(t, "GET", "/settings/projects/easy", nil, 200)); strings.Contains(body, "data-field-screen") || strings.Contains(body, `href="#fields"`) {
		t.Errorf("a simple project has the section")
	}
	mustLogin(t, srv, "mia", "mia-password-1").want(t, "GET", "/settings/projects/alpha", nil, 403)
}

func scrIssue(t *testing.T, c *sess, body map[string]any) int64 {
	t.Helper()
	return writtenID(t, c.want(t, "POST", "/api/v1/issues", body, 201))
}

func TestSimpleProjectHasNoScreens(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Env", "type": "text"}, 201)
	epic := scrIssue(t, admin, map[string]any{"title": "E", "project": "alpha", "type": "epic"})
	child := scrIssue(t, admin, map[string]any{"title": "C", "project": "alpha", "parent": epic, "due": "2026-03-01"})
	admin.want(t, "PUT", "/api/v1/field-config?project=alpha", map[string]any{"fields": []any{map[string]any{"key": "value", "required": true}}}, 200)
	admin.want(t, "PUT", "/api/v1/field-config", map[string]any{"fields": []any{
		map[string]any{"key": "due", "required": true}, map[string]any{"key": "parent", "required": true},
		map[string]any{"key": "cf_env", "on_view": false, "on_create": false}}}, 200)
	admin.want(t, "PUT", "/api/v1/projects/alpha/mode", map[string]any{"mode": "simple"}, 200)

	var s screenJSON
	json.Unmarshal(admin.want(t, "GET", "/api/v1/field-config?project=alpha&type=task", nil, 200), &s)
	if s.Own {
		t.Errorf("own: %+v", s)
	}
	for _, f := range s.Fields {
		if f.Source != "builtin" || !f.OnView || f.Required && !slices.Contains([]string{"title", "project", "type", "status"}, f.Key) {
			t.Errorf("a line reaches a simple project: %+v", f)
		}
	}
	scrIssue(t, admin, map[string]any{"title": "Bare", "project": "alpha"})
	path := "/api/v1/issues/" + store.Itoa(child)
	admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_env": "prod"}}, 200)
	if body := string(admin.want(t, "GET", path, nil, 200)); !strings.Contains(body, `"prod"`) {
		t.Errorf("value: %s", body)
	}
	admin.want(t, "PATCH", path, map[string]any{"due": ""}, 200)
	admin.want(t, "DELETE", path+"/links?type=child_of&to="+store.Itoa(epic), nil, 200)
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "Still asked", "project": "beta"}, 400)
}

func TestFieldConfigRights(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	u, mia := newUser(t, admin, "mia")
	body := map[string]any{"fields": []any{map[string]any{"key": "due", "required": true}}}

	setRole(t, admin, "alpha", u.ID, "developer")
	mia.want(t, "PUT", "/api/v1/field-config?project=alpha", body, 403)
	mia.want(t, "PUT", "/api/v1/field-config", body, 403)

	setRole(t, admin, "alpha", u.ID, "administrator")
	mia.want(t, "PUT", "/api/v1/field-config", body, 403)
	mia.want(t, "PUT", "/api/v1/field-config?project=alpha", body, 200)
}

func TestRequiredParentUnlink(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	epic := scrIssue(t, admin, map[string]any{"title": "E", "project": "alpha", "type": "epic"})
	child := scrIssue(t, admin, map[string]any{"title": "C", "project": "alpha", "parent": epic})
	admin.want(t, "PUT", "/api/v1/field-config?project=alpha", map[string]any{"fields": []any{map[string]any{"key": "parent", "required": true}}}, 200)

	link := "/api/v1/issues/" + store.Itoa(child) + "/links?type=child_of&to=" + store.Itoa(epic)
	if got := string(admin.want(t, "DELETE", link, nil, 400)); !strings.Contains(got, "parent is required") {
		t.Errorf("%s", got)
	}
	// an epic is not asked for a parent
	scrIssue(t, admin, map[string]any{"title": "Top", "project": "alpha", "type": "epic"})
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "Orphan", "project": "alpha"}, 400)
}

func TestRequiredOnMoveTypeChangeAndMCPCreate(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	u, _ := newUser(t, admin, "mia")
	setRole(t, admin, "alpha", u.ID, "developer")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Env", "type": "text"}, 201)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Tester", "type": "user"}, 201)
	admin.want(t, "PUT", "/api/v1/field-config?project=beta", map[string]any{"fields": []any{
		map[string]any{"key": "cf_env", "required": true}, map[string]any{"key": "cf_tester", "required": true}}}, 200)
	admin.want(t, "PUT", "/api/v1/field-config?type=bug", map[string]any{"fields": []any{map[string]any{"key": "due", "required": true}}}, 200)

	bare := scrIssue(t, admin, map[string]any{"title": "Bare", "project": "alpha"})
	admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(bare), map[string]any{"type": "bug"}, 200)
	admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(bare), map[string]any{"project": "beta"}, 200)

	held := scrIssue(t, admin, map[string]any{"title": "Held", "project": "alpha", "fields": map[string]any{"cf_tester": "mia"}})
	got := string(admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(held), map[string]any{"project": "beta"}, 400))
	if !strings.Contains(got, "cf_tester") || !strings.Contains(got, "required") {
		t.Errorf("a move that drops a required value: %s", got)
	}

	ok, said := mcpTool(t, srv, usersToken, "create_task", map[string]any{"author": "dev", "title": "Over MCP", "project": "beta"})
	if ok || !strings.Contains(said, "cf_env") || !strings.Contains(said, "required") {
		t.Errorf("MCP: %s", said)
	}
}

func TestDeletedProjectLeavesNoScreen(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	for _, q := range []string{"?project=alpha", "?project=alpha&type=bug"} {
		admin.want(t, "PUT", "/api/v1/field-config"+q, map[string]any{"fields": []any{map[string]any{"key": "due", "required": true}}}, 200)
	}
	admin.want(t, "DELETE", "/api/v1/projects/alpha", nil, 200)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "alpha"}, 201)
	for _, q := range []string{"?project=alpha", "?project=alpha&type=bug"} {
		var s screenJSON
		json.Unmarshal(admin.want(t, "GET", "/api/v1/field-config"+q, nil, 200), &s)
		if s.Own || slices.ContainsFunc(s.Fields, func(f screenField) bool { return f.Key == "due" && f.Required }) {
			t.Errorf("%s: %+v", q, s)
		}
	}
}
