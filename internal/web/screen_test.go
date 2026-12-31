package web

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Every name and value here is made up.

type screenJSON struct {
	Own    bool `json:"own"`
	Fields []struct {
		Key      string `json:"key"`
		OnCreate bool   `json:"on_create"`
		OnView   bool   `json:"on_view"`
		Required bool   `json:"required"`
		Source   string `json:"source"`
	} `json:"fields"`
}

func setScreen(t *testing.T, srv *httptest.Server, scope string, code int, fields ...map[string]any) string {
	t.Helper()
	if fields == nil {
		fields = []map[string]any{}
	}
	return string(call(t, srv, "PUT", "/api/v1/field-config?"+scope, map[string]any{"fields": fields, "author": "dev"}, code))
}

func detailScreen(t *testing.T, srv *httptest.Server, id int64) []string {
	t.Helper()
	var d struct {
		Screen []string `json:"screen"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/v1/issues/"+store.Itoa(id), nil, 200), &d)
	return d.Screen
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
	i := slices.IndexFunc(s.Fields, func(f struct {
		Key      string `json:"key"`
		OnCreate bool   `json:"on_create"`
		OnView   bool   `json:"on_view"`
		Required bool   `json:"required"`
		Source   string `json:"source"`
	}) bool {
		return f.Key == "cf_env"
	})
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
	keys := detailScreen(t, srv, made.ID)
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
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Env", "type": "text"}, 201)
	var old struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "Old", "project": "alpha"}, 201), &old)
	setScreen(t, srv, "project=alpha", 200,
		map[string]any{"key": "cf_env", "required": true},
		map[string]any{"key": "due", "required": true},
		map[string]any{"key": "tags", "required": true})

	body := map[string]any{"title": "T", "project": "alpha"}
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
	admin.want(t, "PATCH", "/api/v1/issues/"+store.Itoa(old.ID), map[string]any{"title": "Renamed"}, 200)
	for key, patch := range map[string]map[string]any{
		"due":    {"due": ""},
		"tags":   {"tags": []string{}},
		"cf_env": {"fields": map[string]any{"cf_env": nil}},
	} {
		got := string(admin.want(t, "PATCH", path, patch, 400))
		if !strings.Contains(got, key) {
			t.Errorf("clearing %s: %s", key, got)
		}
		if key == "due" {
			continue // not a field of a bulk edit
		}
		got = string(admin.want(t, "POST", "/api/v1/issues/bulk", bulkOf(made.ID, patch), 400))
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
