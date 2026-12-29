package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// "crew" holds browse, create, comment and take; @assignee adds what a case names.
func assigneeBoard(t *testing.T, own ...string) (*httptest.Server, *store.Store, *sess, func(role []string, own ...string)) {
	t.Helper()
	srv, st, admin, _ := rightsBoard(t)
	files, err := store.NewFiles(t.TempDir(), 1024, time.Hour)
	store.Must(t, err)
	st.Files = files
	base := seededGrants(t, admin)
	delete(base, "edit")
	delete(base, "transition")
	for p, roles := range seededGrants(t, admin) {
		if p == "edit" || p == "transition" {
			base[p] = slices.DeleteFunc(roles, func(r string) bool { return r == "@assignee" })
		}
	}
	var schemes struct{ Items []struct{ ID int64 } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &schemes)
	set := func(role []string, own ...string) {
		t.Helper()
		grants := map[string][]string{}
		for p, roles := range base {
			grants[p] = slices.Clone(roles)
		}
		for _, p := range role {
			grants[p] = append(grants[p], "crew")
		}
		for _, p := range own {
			grants[p] = append(grants[p], "@assignee")
		}
		admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", schemes.Items[0].ID), map[string]any{"grants": grants}, 200)
	}
	set([]string{"browse", "create", "comment", "take"}, own...)
	return srv, st, admin, set
}

func made(t *testing.T, admin *sess, body map[string]any) (int64, string) {
	t.Helper()
	body["title"] = "a"
	if body["project"] == nil {
		body["project"] = "infra"
	}
	var out struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", body, 201), &out)
	return out.ID, fmt.Sprintf("/api/v1/issues/%d", out.ID)
}

func refusedFor(out []byte, perm string) bool { return strings.Contains(string(out), `\"`+perm+`\"`) }

func TestAssigneeRightsOnOwnIssueOnly(t *testing.T) {
	srv, st, admin, _ := assigneeBoard(t, "edit", "transition")
	tok, _ := agentWithRole(t, srv, admin, "bot-own", "crew")
	admin.want(t, "PUT", "/api/v1/projects/infra/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	own, ownPath := made(t, admin, map[string]any{"assignee": "bot-own"})
	other, otherPath := made(t, admin, map[string]any{"assignee": "somebody"})
	free, _ := made(t, admin, map[string]any{})

	rest := func(method, path string, body any, want int, perm string) []byte {
		t.Helper()
		code, out := withToken(t, srv, tok, method, path, body)
		if code != want || perm != "" && !refusedFor(out, perm) {
			t.Errorf("%s %s %v: %d, want %d %s %s", method, path, body, code, want, perm, out)
		}
		return out
	}
	for _, c := range []struct {
		method, sub string
		body        any
		ok          int
		perm        string
	}{
		{"PATCH", "", map[string]any{"title": "mine"}, 200, "edit"},
		{"PATCH", "", map[string]any{"status": "todo"}, 200, "transition"},
		{"PATCH", "", map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []any{map[string]any{"text": "x"}}}}}, 200, "edit"},
		{"POST", "/worklog", map[string]any{"hours": 1}, 201, "edit"},
	} {
		rest(c.method, ownPath+c.sub, c.body, c.ok, "")
		rest(c.method, otherPath+c.sub, c.body, 403, c.perm)
	}
	// watching needs no more than seeing the issue
	rest("POST", otherPath+"/watch", map[string]any{"watch": true}, 200, "")
	// plan is nobody's here
	rest("PATCH", ownPath, map[string]any{"priority": "P0"}, 403, "plan")

	for id, want := range map[int64]bool{own: true, other: false} {
		ok, text := mcpTool(t, srv, tok, "update_task", map[string]any{"id": id, "title": "by mcp"})
		if ok != want || !want && !strings.Contains(text, `"edit"`) {
			t.Errorf("MCP edit #%d: %v %s", id, ok, text)
		}
		ok, text = mcpTool(t, srv, tok, "log_work", map[string]any{"id": id, "hours": 1})
		if ok != want {
			t.Errorf("MCP log_work #%d: %v %s", id, ok, text)
		}
		code, out := attachFile(t, srv, tok, fmt.Sprintf("/api/v1/issues/%d/attachments", id))
		if (code == 201) != want || !want && !refusedFor(out, "edit") {
			t.Errorf("attach #%d: %d %s", id, code, out)
		}
		code, out = withToken(t, srv, tok, "POST", "/api/v1/command", map[string]any{"ids": []int64{id}, "command": "state todo"})
		if (code == 200) != want || !want && code != 403 {
			t.Errorf("command #%d: %d %s", id, code, out)
		}
	}

	// bulk is all or nothing, and the dry run says the same
	before := boardState(t, st)
	for _, dry := range []bool{false, true} {
		out := rest("POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{own, other}, "status": "in_progress", "dry_run": dry}, 403, "transition")
		if !strings.Contains(string(out), fmt.Sprintf("#%d", other)) {
			t.Errorf("bulk dry=%v does not name #%d: %s", dry, other, out)
		}
		rest("POST", "/api/v1/command", map[string]any{"ids": []int64{own, other}, "command": "state done", "dry_run": dry}, 403, "transition")
	}
	if got := boardState(t, st); got != before {
		t.Error("a refused batch wrote")
	}

	// take and start at once; giving away and editing at once, then nothing
	rest("PATCH", fmt.Sprintf("/api/v1/issues/%d", free), map[string]any{"assignee": "me", "status": "in_progress"}, 200, "")
	rest("PATCH", ownPath, map[string]any{"assignee": "", "title": "bye"}, 200, "")
	rest("PATCH", ownPath, map[string]any{"title": "again"}, 403, "edit")
	// taking does not bring the right to take somebody else's
	rest("PATCH", otherPath, map[string]any{"assignee": "me", "status": "todo"}, 403, "")
	bulkFree, _ := made(t, admin, map[string]any{})
	rest("POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{bulkFree}, "assignee": "me", "status": "todo"}, 200, "")
}

func TestAssigneeRightsNeedTakeFromTheRole(t *testing.T) {
	srv, _, admin, set := assigneeBoard(t)
	tok, _ := agentWithRole(t, srv, admin, "bot-own", "crew")
	set([]string{"browse"}, "take", "edit")
	_, free := made(t, admin, map[string]any{})
	code, out := withToken(t, srv, tok, "PATCH", free, map[string]any{"assignee": "me", "title": "x"})
	if code != 403 {
		t.Errorf("@assignee take or edit taken by naming oneself: %d %s", code, out)
	}
	// its own issue may be dropped with it
	_, mine := made(t, admin, map[string]any{"assignee": "bot-own"})
	if code, out := withToken(t, srv, tok, "PATCH", mine, map[string]any{"assignee": ""}); code != 200 {
		t.Errorf("drop: %d %s", code, out)
	}
}

func TestAssigneeRightsForAViewer(t *testing.T) {
	_, _, admin, _ := assigneeBoard(t, "edit", "transition", "comment")
	u, s := newUser(t, admin, "vera")
	setRole(t, admin, "infra", u.ID, "viewer")
	_, mine := made(t, admin, map[string]any{"assignee": "vera"})
	_, hidden := made(t, admin, map[string]any{"assignee": "vera", "project": "docs"})
	s.want(t, "PATCH", mine, map[string]any{"title": "v", "status": "todo"}, 200)
	s.want(t, "POST", mine+"/comments", map[string]any{"text": "v"}, 201)
	s.want(t, "PATCH", hidden, map[string]any{"title": "v"}, 404)
	s.want(t, "POST", hidden+"/comments", map[string]any{"text": "v"}, 404)
}

func TestAssigneeRightsForLinks(t *testing.T) {
	srv, _, admin, _ := assigneeBoard(t, "edit")
	tok, _ := agentWithRole(t, srv, admin, "bot-own", "crew")
	mine, minePath := made(t, admin, map[string]any{"assignee": "bot-own"})
	other, otherPath := made(t, admin, map[string]any{"assignee": "somebody"})
	epic, _ := made(t, admin, map[string]any{"type": "epic"})
	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{minePath + "/links", map[string]any{"type": "blocked_by", "to": other}},
		{otherPath + "/links", map[string]any{"type": "relates_to", "to": mine}},
	} {
		if code, out := withToken(t, srv, tok, "POST", c.path, c.body); code >= 300 {
			t.Errorf("link %s %v: %d %s", c.path, c.body, code, out)
		}
	}
	// the other issue would become the dependent one
	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{minePath + "/links", map[string]any{"type": "blocks", "to": other}},
		{minePath + "/links", map[string]any{"type": "parent_of", "to": other}},
		{minePath + "/links", map[string]any{"type": "duplicated_by", "to": other}},
		{otherPath + "/links", map[string]any{"type": "subtask_of", "to": mine}},
		{otherPath + "/links", map[string]any{"type": "blocked_by", "to": mine}},
	} {
		if code, out := withToken(t, srv, tok, "POST", c.path, c.body); code != 403 {
			t.Errorf("link that changes another's issue %s %v: %d %s", c.path, c.body, code, out)
		}
	}
	if code, out := withToken(t, srv, tok, "PATCH", minePath, map[string]any{"parent": fmt.Sprint(epic)}); code != 200 {
		t.Errorf("parent of one's own: %d %s", code, out)
	}
	third, _ := made(t, admin, map[string]any{})
	if code, out := withToken(t, srv, tok, "POST", otherPath+"/links", map[string]any{"type": "blocks", "to": third}); code != 403 {
		t.Errorf("link between two others: %d %s", code, out)
	}
}

func TestAssigneeRightsInTheInterface(t *testing.T) {
	_, _, admin, set := assigneeBoard(t)
	set([]string{"browse"}, "edit", "transition")
	u, s := newUser(t, admin, "vera")
	setRole(t, admin, "infra", u.ID, "crew")
	mine, minePath := made(t, admin, map[string]any{"assignee": "vera"})
	other, otherPath := made(t, admin, map[string]any{"assignee": "somebody"})
	for _, path := range []string{minePath, otherPath} {
		admin.want(t, "PATCH", path, map[string]any{"status": "in_progress"}, 200)
	}
	get := func(path string) string {
		t.Helper()
		return string(s.want(t, "GET", path, nil, 200))
	}
	tag := func(page string, id int64) string {
		t.Helper()
		m := regexp.MustCompile(fmt.Sprintf(`<article[^>]*data-id="%d"[^>]*>`, id)).FindString(page)
		if m == "" {
			t.Fatalf("no #%d on the board: %q", id, regexp.MustCompile(`(<article|data-id=)[^>]{0,120}`).FindAllString(page, 8))
		}
		return m
	}
	board := get("/?project=infra")
	if !strings.Contains(tag(board, mine), `draggable="true"`) || strings.Contains(tag(board, other), "draggable") {
		t.Errorf("board: %s / %s", tag(board, mine), tag(board, other))
	}
	for _, path := range []string{"/?project=infra", "/search?project=infra"} {
		page := get(path)
		if !strings.Contains(page, fmt.Sprintf(`value="%d"`, mine)) || strings.Contains(page, fmt.Sprintf(`class="pick" value="%d"`, other)) || strings.Contains(page, fmt.Sprintf(`class="pick csel" value="%d"`, other)) {
			t.Errorf("%s: pick boxes", path)
		}
	}
	card := func(id int64) string {
		t.Helper()
		var x struct{ Key string }
		json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &x)
		return get("/browse/" + x.Key)
	}
	for _, mark := range []string{`data-inline="title"`, `data-field="status" data-kind="list" tabindex`, `data-field="type" data-kind="list" tabindex`} {
		if !strings.Contains(card(mine), mark) || strings.Contains(card(other), mark) {
			t.Errorf("card: %s", mark)
		}
	}
	if !strings.Contains(card(other), "data-readonly") || strings.Contains(card(mine), "data-readonly") {
		t.Error("card: read-only mark")
	}
}

func TestAssigneeRoleIsNotARole(t *testing.T) {
	_, st, admin, set := assigneeBoard(t)
	u, _ := newUser(t, admin, "vera")
	admin.want(t, "PATCH", "/api/v1/roles/@assignee", map[string]any{"name": "x"}, 409)
	admin.want(t, "DELETE", "/api/v1/roles/@assignee", nil, 409)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/members",
		map[string]any{"subject_kind": "user", "subject": fmt.Sprint(u.ID), "role": "@assignee"}, 400)
	if _, err := st.DB.Exec(fmt.Sprintf(`INSERT INTO project_role_members(project, user_id, role) VALUES ('docs', %d, '@assignee')`, u.ID)); err == nil {
		t.Error("the database took a member of @assignee")
	}
	if out := admin.want(t, "GET", "/api/v1/roles", nil, 200); strings.Contains(string(out), "@assignee") {
		t.Errorf("listed among roles: %s", out)
	}
	var schemes struct{ Items []struct{ ID int64 } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &schemes)
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", schemes.Items[0].ID),
		map[string]any{"grants": map[string]any{"browse": []string{"@assignee"}}}, 400)

	set([]string{"browse"}, "edit")
	set([]string{"browse"})
	page := string(admin.want(t, "GET", "/settings/permissions", nil, 200))
	for _, perm := range []string{"edit", "transition", "comment", "take", "plan"} {
		if !strings.Contains(page, `name="`+perm+`:@assignee"`) {
			t.Errorf("no cell for %s", perm)
		}
	}
	for _, perm := range []string{"browse", "create", "assign", "delete", "manage_sprints", "administer"} {
		if strings.Contains(page, `name="`+perm+`:@assignee"`) {
			t.Errorf("a cell for %s", perm)
		}
	}
	journal := string(admin.want(t, "GET", "/api/v1/audit?limit=50", nil, 200))
	if strings.Count(journal, "@assignee") < 2 {
		t.Errorf("grant and revoke are not in the settings journal: %s", journal)
	}
}

func attachFile(t *testing.T, srv *httptest.Server, token, path string) (int, []byte) {
	t.Helper()
	resp, out := do(t, "POST", srv.URL+path, "data", bearer(token), header("X-Filename", "a.txt"))
	return resp.StatusCode, []byte(out)
}
