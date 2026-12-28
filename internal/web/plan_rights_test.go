package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// A board where "crew" may hold exactly the rights a case names, on infra and docs.
func rightsBoard(t *testing.T) (*httptest.Server, *store.Store, *sess, func(perms ...string)) {
	t.Helper()
	srv, st := usersServer(t, "infra", "docs")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/roles", map[string]any{"key": "crew", "name": "Crew"}, 201)
	base := seededGrants(t, admin)
	var schemes struct{ Items []struct{ ID int64 } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &schemes)
	scheme := fmt.Sprintf("/api/v1/permission-schemes/%d", schemes.Items[0].ID)
	return srv, st, admin, func(perms ...string) {
		t.Helper()
		grants := map[string][]string{}
		for p, roles := range base {
			grants[p] = append([]string{}, roles...)
		}
		grants["browse"] = append(grants["browse"], "crew")
		for _, p := range perms {
			grants[p] = append(grants[p], "crew")
		}
		admin.want(t, "PATCH", scheme, map[string]any{"grants": grants}, 200)
	}
}

func TestEachFieldAsksForItsRight(t *testing.T) {
	srv, _, admin, grant := rightsBoard(t)
	tok, id := agentWithRole(t, srv, admin, "bot-crew", "crew")
	setRole(t, admin, "docs", id, "crew")
	var made struct{ ID int64 }
	cases := []struct {
		right string
		body  map[string]any
	}{
		{"edit", map[string]any{"title": "new"}},
		{"edit", map[string]any{"description": "new"}},
		{"edit", map[string]any{"refs": "new"}},
		{"edit", map[string]any{"type": "bug"}},
		{"edit", map[string]any{"tags": []string{}}},
		{"edit", map[string]any{"estimate": 3}},
		{"edit", map[string]any{"estimate_hours": 2}},
		{"edit", map[string]any{"remaining_hours": 1}},
		{"plan", map[string]any{"priority": "P0"}},
		{"plan", map[string]any{"value": 4}},
		{"plan", map[string]any{"start_date": "2030-01-01"}},
		{"plan", map[string]any{"due": "2030-02-01"}},
		{"plan", map[string]any{"sprint": "backlog"}},
		{"plan", map[string]any{"fix_version": "none"}},
		{"plan", map[string]any{"project": "docs"}},
		{"take", map[string]any{"assignee": "bot-crew"}},
		{"transition", map[string]any{"status": "todo"}},
		{"comment", map[string]any{"comment": "hi"}},
	}
	admin.want(t, "PUT", "/api/v1/projects/infra/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	var epic struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "e", "project": "infra", "type": "epic"}, 201), &epic)
	cases = append(cases, struct {
		right string
		body  map[string]any
	}{"edit", map[string]any{"parent": fmt.Sprint(epic.ID)}}, struct {
		right string
		body  map[string]any
	}{"edit", map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []any{map[string]any{"text": "x"}}}}}})
	for _, c := range cases {
		json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra"}, 201), &made)
		path := fmt.Sprintf("/api/v1/issues/%d", made.ID)
		var others []string
		for _, p := range []string{"create", "edit", "assign", "take", "plan", "transition", "comment"} {
			if p != c.right && !(c.right == "take" && p == "assign") {
				others = append(others, p)
			}
		}
		grant(others...)
		code, out := withToken(t, srv, tok, "PATCH", path, c.body)
		if code != 403 || !strings.Contains(string(out), `\"`+c.right+`\"`) {
			t.Errorf("%v without %s: %d %s", c.body, c.right, code, out)
		}
		grant(c.right, "create")
		if code, out := withToken(t, srv, tok, "PATCH", path, c.body); code != 200 {
			t.Errorf("%v with %s: %d %s", c.body, c.right, code, out)
		}
	}
	// several fields need every right
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra"}, 201), &made)
	grant("edit")
	code, out := withToken(t, srv, tok, "PATCH", fmt.Sprintf("/api/v1/issues/%d", made.ID), map[string]any{"title": "b", "priority": "P0"})
	if code != 403 || !strings.Contains(string(out), "plan") {
		t.Errorf("title and priority with edit only: %d %s", code, out)
	}
}

func TestPlanActionsAskForPlan(t *testing.T) {
	srv, _, admin, grant := rightsBoard(t)
	tok, _ := agentWithRole(t, srv, admin, "bot-crew", "crew")
	var a, b struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra"}, 201), &a)
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "b", "project": "infra"}, 201), &b)
	var sp struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201), &sp)
	calls := []struct {
		name, method, path string
		body               map[string]any
	}{
		{"rank", "POST", fmt.Sprintf("/api/v1/issues/%d/move", b.ID), map[string]any{"before": a.ID}},
		{"sprint plan", "POST", fmt.Sprintf("/api/v1/sprints/%d/plan", sp.ID), map[string]any{"add": []int64{a.ID}}},
		{"bulk priority", "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{a.ID}, "priority": "P0"}},
		{"command", "POST", "/api/v1/command", map[string]any{"ids": []int64{a.ID}, "command": "priority P1"}},
	}
	for _, c := range calls {
		grant("edit", "assign", "transition", "comment", "create")
		if code, out := withToken(t, srv, tok, c.method, c.path, c.body); code != 403 || !strings.Contains(string(out), "plan") {
			t.Errorf("%s without plan: %d %s", c.name, code, out)
		}
		grant("plan")
		if code, out := withToken(t, srv, tok, c.method, c.path, c.body); code != 200 {
			t.Errorf("%s with plan: %d %s", c.name, code, out)
		}
	}
}

func TestTakeWithoutAssign(t *testing.T) {
	srv, st, admin, grant := rightsBoard(t)
	tok, _ := agentWithRole(t, srv, admin, "bot-one", "crew")
	tok2, _ := agentWithRole(t, srv, admin, "bot-two", "crew")
	grant("take", "comment")
	mk := func(who string) (string, int64) {
		var made struct{ ID int64 }
		json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra", "assignee": who}, 201), &made)
		return fmt.Sprintf("/api/v1/issues/%d", made.ID), made.ID
	}
	do := func(token, path, who string, want int) {
		t.Helper()
		if code, out := withToken(t, srv, token, "PATCH", path, map[string]any{"assignee": who}); code != want {
			t.Errorf("%s := %q: %d, want %d %s", path, who, code, want, out)
		}
	}
	free, _ := mk("")
	do(tok, free, "bot-two", 403)
	do(tok, free, "me", 200)
	do(tok, free, "bot-one", 200) // unchanged
	do(tok2, free, "bot-two", 403)
	do(tok2, free, "", 403)
	do(tok, free, "bot-two", 403)
	do(tok, free, "", 200)
	busy, _ := mk("somebody")
	do(tok, busy, "bot-one", 403)
	do(tok, busy, "", 403)

	// a later user with the textual name cannot release what was never linked
	stale, _ := mk("zoe")
	zoe, zoeSess := newUser(t, admin, "zoe")
	setRole(t, admin, "infra", zoe.ID, "crew")
	if code, _ := zoeSess.do(t, "PATCH", stale, map[string]any{"assignee": ""}); code != 403 {
		t.Errorf("release of an unlinked name: %d", code)
	}

	// bulk is all or nothing and names the issue
	_, a := mk("")
	_, b := mk("somebody")
	code, out := withToken(t, srv, tok, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{a, b}, "assignee": "me"})
	if code != 403 || !strings.Contains(string(out), fmt.Sprintf("#%d", b)) {
		t.Errorf("bulk take: %d %s", code, out)
	}
	if got := assigneeOf(t, st, a); got != "" {
		t.Errorf("bulk left a partial write: %q", got)
	}

	// two takes at once
	for range 5 {
		path, id2 := mk("")
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i, token := range []string{tok, tok2} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i], _ = withToken(t, srv, token, "PATCH", path, map[string]any{"assignee": "me"})
			}()
		}
		wg.Wait()
		if codes[0]+codes[1] != 200+403 {
			t.Fatalf("two takes of #%d: %v, assignee %q", id2, codes, assigneeOf(t, st, id2))
		}
	}
}

func TestSharedTokenStillAssignsAnyone(t *testing.T) {
	srv, _, admin, _ := rightsBoard(t)
	var made struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra"}, 201), &made)
	body := map[string]any{"assignee": "anyone", "priority": "P0", "title": "b", "author": "script"}
	if code, out := withToken(t, srv, usersToken, "PATCH", fmt.Sprintf("/api/v1/issues/%d", made.ID), body); code != 200 {
		t.Fatalf("shared token: %d %s", code, out)
	}
}
