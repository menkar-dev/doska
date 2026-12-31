package web

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Every name and value here is made up.

func fieldProjects(t *testing.T, s *sess, key string) (found bool, projects []string) {
	t.Helper()
	var list struct {
		Items []struct {
			Key      string    `json:"key"`
			Projects *[]string `json:"projects"`
		} `json:"items"`
	}
	store.Must(t, json.Unmarshal(s.want(t, "GET", "/api/v1/fields?limit=200", nil, 200), &list))
	for _, f := range list.Items {
		if f.Key == key {
			if f.Projects == nil {
				return true, nil
			}
			return true, *f.Projects
		}
	}
	return false, nil
}

func TestFieldOfChosenProjectsOverREST(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	miaUser, mia := newUser(t, admin, "mia")
	setRole(t, admin, "alpha", miaUser.ID, "developer")
	bobUser, bob := newUser(t, admin, "bob")
	setRole(t, admin, "beta", bobUser.ID, "developer")

	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Nowhere", "type": "text", "projects": []string{"gamma"}}, 400)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Common", "type": "text"}, 201)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Stand", "type": "select", "options": []map[string]any{{"name": "Prod"}}, "projects": []string{"ALPHA"}}, 201)
	mia.want(t, "PATCH", "/api/v1/fields/cf_stand", map[string]any{"projects": []string{}}, 403)

	if ok, p := fieldProjects(t, admin, "cf_common"); !ok || p != nil {
		t.Errorf("a field of all projects: %v %v", ok, p)
	}
	if ok, p := fieldProjects(t, mia, "cf_stand"); !ok || !slices.Equal(p, []string{"alpha"}) {
		t.Errorf("its member: %v %v", ok, p)
	}
	if ok, _ := fieldProjects(t, bob, "cf_stand"); ok {
		t.Error("a reader of none of its projects sees the field")
	}

	var a, b struct{ ID int64 }
	store.Must(t, json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "A", "project": "alpha", "fields": map[string]any{"cf_stand": "prod"}}, 201), &a))
	store.Must(t, json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "B", "project": "beta"}, 201), &b))
	pa, pb := "/api/v1/issues/"+store.Itoa(a.ID), "/api/v1/issues/"+store.Itoa(b.ID)
	set := map[string]any{"fields": map[string]any{"cf_stand": "prod"}}
	if out := string(admin.want(t, "PATCH", pb, set, 400)); !strings.Contains(out, "not a field of the project beta") {
		t.Errorf("refusal: %s", out)
	}
	// for bob the field answers as one that does not exist
	hidden := string(bob.want(t, "PATCH", pb, set, 400))
	absent := string(bob.want(t, "PATCH", pb, map[string]any{"fields": map[string]any{"cf_nothing": "prod"}}, 400))
	if strings.ReplaceAll(hidden, "cf_stand", "cf_nothing") != absent {
		t.Errorf("told apart:\n%s\n%s", hidden, absent)
	}
	for _, q := range []string{"/api/v1/search?jql=cf_stand%20%3D%20Prod", "/api/v1/search?jql=Stand%20%3D%20Prod"} {
		if out := string(bob.want(t, "GET", q, nil, 400)); strings.Contains(out, "Stand is") || strings.Contains(out, "Prod |") {
			t.Errorf("%s: %s", q, out)
		}
		mia.want(t, "GET", q, nil, 200)
	}
	for _, q := range []string{"/api/v1/jql/suggest?q=&pos=0", "/api/v1/command/suggest?q=&pos=0", "/api/v1/field-config", "/api/v1/field-config?project=beta", "/?project=beta", "/backlog?project=beta", "/search?jql=project%20%3D%20beta", "/browse/" + store.Itoa(b.ID)} {
		code, out := bob.do(t, "GET", q, nil)
		if code == 200 && (strings.Contains(string(out), "cf_stand") || strings.Contains(string(out), "Stand")) {
			t.Errorf("%s names the field", q)
		}
	}
	admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "stands", "jql": "project = alpha AND cf_stand = Prod"}, 201)
	if got := filterNames(t, bob.want(t, "GET", "/api/v1/filters", nil, 200)); len(got) != 0 {
		t.Errorf("bob's filters: %v", got)
	}

	// a required field is required only where the field is
	admin.want(t, "PUT", "/api/v1/field-config", map[string]any{"fields": []any{map[string]any{"key": "cf_stand", "required": true}}}, 200)
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "C", "project": "beta"}, 201)
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "D", "project": "alpha"}, 400)
	admin.want(t, "PUT", "/api/v1/field-config?project=beta", map[string]any{"fields": []any{map[string]any{"key": "cf_stand", "on_view": true}}}, 400)

	held := func() map[string]string {
		var d struct {
			Fields map[string]json.RawMessage `json:"fields"`
		}
		store.Must(t, json.Unmarshal(admin.want(t, "GET", pa, nil, 200), &d))
		out := map[string]string{}
		for k, v := range d.Fields {
			out[k] = string(v)
		}
		return out
	}

	// taken away, the value stays in the database and comes back with the project
	patch := func(projects []string, seen any) {
		t.Helper()
		body := map[string]any{"projects": projects}
		if seen != nil {
			body["if_seen"] = map[string]any{"projects": seen}
		}
		admin.want(t, "PATCH", "/api/v1/fields/cf_stand", body, 200)
	}
	patch([]string{"beta"}, []string{"alpha"})
	admin.want(t, "PATCH", "/api/v1/fields/cf_stand", map[string]any{"projects": []string{}}, 400)
	admin.want(t, "PATCH", "/api/v1/fields/cf_stand", map[string]any{"projects": []string{}, "if_seen": map[string]any{"projects": []string{"alpha"}}}, 409)
	if got := held(); got["cf_stand"] != "" {
		t.Errorf("shown in a project without the field: %v", got)
	}
	admin.want(t, "PATCH", "/api/v1/fields/cf_stand", map[string]any{"name": "Stand"}, 200)
	if _, p := fieldProjects(t, admin, "cf_stand"); !slices.Equal(p, []string{"beta"}) {
		t.Errorf("a PATCH without projects: %v", p)
	}
	patch([]string{"beta", "alpha"}, nil)
	if got := held(); got["cf_stand"] != `"prod"` {
		t.Errorf("back: %v", got)
	}
	// a moved issue keeps it too
	patch([]string{"alpha"}, nil)
	admin.want(t, "PATCH", pa, map[string]any{"project": "beta"}, 200)
	if got := held(); got["cf_stand"] != "" {
		t.Errorf("after the move: %v", got)
	}
	admin.want(t, "PATCH", pa, map[string]any{"project": "alpha"}, 200)
	if got := held(); got["cf_stand"] != `"prod"` {
		t.Errorf("after the move back: %v", got)
	}

	// the last project deleted does not make it a field of all
	admin.want(t, "DELETE", "/api/v1/projects/alpha?delete_tasks=1", nil, 200)
	if ok, p := fieldProjects(t, admin, "cf_stand"); !ok || p == nil || len(p) != 0 {
		t.Errorf("after the delete: %v %#v", ok, p)
	}
	if ok, _ := fieldProjects(t, bob, "cf_stand"); ok {
		t.Error("bob sees a field of no project")
	}
	admin.want(t, "PATCH", "/api/v1/fields/cf_stand", map[string]any{"projects": []string{}}, 400)
	admin.want(t, "PATCH", pb, set, 400)
}

// A moved issue keeps its history; who may not learn of the field reads none of it.
func TestFieldHistoryOfAHiddenField(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	bobUser, bob := newUser(t, admin, "bob")
	setRole(t, admin, "beta", bobUser.ID, "developer")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Quayside", "type": "text", "projects": []string{"alpha"}}, 201)
	var a struct{ ID int64 }
	store.Must(t, json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "A", "project": "alpha"}, 201), &a))
	path := "/api/v1/issues/" + store.Itoa(a.ID)
	bob.want(t, "GET", path, nil, 404)
	for _, v := range []string{"firstsecret", "secondsecret"} {
		admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_quayside": v}}, 200)
	}
	admin.want(t, "PATCH", path, map[string]any{"project": "beta"}, 200)
	// bob watches the issue, so whatever is written to it next reaches his notifications
	bob.want(t, "POST", path+"/watch", map[string]any{}, 200)
	admin.want(t, "PATCH", path, map[string]any{"project": "alpha"}, 200)
	admin.want(t, "PATCH", path, map[string]any{"fields": map[string]any{"cf_quayside": "thirdsecret"}}, 200)
	admin.want(t, "PATCH", path, map[string]any{"project": "beta"}, 200)

	leaks := func(where string, out []byte) {
		t.Helper()
		for _, word := range []string{"Quayside", "secret", "cf_quayside"} {
			if strings.Contains(string(out), word) {
				t.Errorf("%s names %q", where, word)
			}
		}
	}
	var page struct {
		Key string
		Log []struct{ ID int64 }
	}
	store.Must(t, json.Unmarshal(admin.want(t, "GET", path, nil, 200), &page))
	for _, q := range []string{path, "/api/v1/activity", "/api/v1/notifications", "/browse/" + page.Key, "/activity", "/inbox"} {
		leaks(q, bob.want(t, "GET", q, nil, 200))
	}
	for _, e := range page.Log {
		for n := range 2 {
			_, out := bob.do(t, "GET", "/browse/"+page.Key+"/diff/"+store.Itoa(e.ID)+"/"+strconv.Itoa(n), nil)
			leaks("diff", out)
		}
	}
	// the only project of the field deleted, bob sees every project there is and still not the field
	admin.want(t, "DELETE", "/api/v1/projects/alpha", nil, 200)
	for _, q := range []string{path, "/api/v1/activity", "/api/v1/notifications", "/browse/" + page.Key} {
		leaks("without alpha "+q, bob.want(t, "GET", q, nil, 200))
	}
	// the administrator still reads it, so the check above is about rights
	if out := string(admin.want(t, "GET", "/api/v1/activity", nil, 200)); !strings.Contains(out, "secondsecret") {
		t.Errorf("activity of the administrator: %s", out)
	}
}
