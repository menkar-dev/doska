package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestOwnBrokenFilterStaysWithItsAuthor(t *testing.T) {
	// a second project mia does not see: only then are filters narrowed for her
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	miaUser, mia := newUser(t, admin, "mia")
	setRole(t, admin, "alpha", miaUser.ID, "developer")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Env", "type": "select", "options": []map[string]any{{"name": "Prod"}}}, 201)
	mia.want(t, "POST", "/api/v1/filters", map[string]any{"name": "mine", "jql": "project = alpha AND Env = Prod"}, 201)
	admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "theirs", "jql": "project = alpha AND Env = Prod"}, 201)
	admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"options": []map[string]any{{"id": "prod", "name": "Production"}}}, 200)

	shown := func() string {
		var f struct{ JQL string }
		store.Must(t, json.Unmarshal(mia.want(t, "GET", "/api/v1/filters/mine", nil, 200), &f))
		return f.JQL
	}
	const want = "project = alpha AND cf_env = Production"
	if got := shown(); got != want {
		t.Errorf("after the rename: %q", got)
	}
	mia.want(t, "GET", "/api/v1/search?filter=mine", nil, 200)

	admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"archived": true}, 200)
	if got := filterNames(t, mia.want(t, "GET", "/api/v1/filters", nil, 200)); len(got) != 1 || got[0] != "mine" {
		t.Errorf("the list: %v", got)
	}
	if got := shown(); got != want {
		t.Errorf("broken: %q", got)
	}
	page := string(mia.want(t, "GET", "/search?filter=mine", nil, 200))
	if !strings.Contains(page, want) || !strings.Contains(page, "field Env is archived") {
		t.Error("the page shows neither the query nor the error")
	}
}

func TestPagesReadFieldDefinitionsOnce(t *testing.T) {
	srv, _ := usersServer(t, "alpha")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Note", "type": "text"}, 201)
	c := newCard(t, admin, "alpha", map[string]any{"cf_note": "x"})
	viewerUser, viewer := newUser(t, admin, "vic")
	setRole(t, admin, "alpha", viewerUser.ID, "viewer")
	reads := func(s *sess, path string) int64 {
		stop := store.CountQueriesWith("FROM fields WHERE type")
		s.want(t, "GET", path, nil, 200)
		return stop()
	}
	for _, path := range []string{"/", "/backlog", "/sprints", "/search?jql=Note+%3D+x", "/browse/" + c.Key, "/reports"} {
		if n := reads(admin, path); n > 1 {
			t.Errorf("%s: %d reads", path, n)
		}
	}
	if n := reads(viewer, "/reports"); n != 0 {
		t.Errorf("a page without custom fields: %d reads", n)
	}
}
