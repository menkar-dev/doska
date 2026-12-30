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

// A new board has the role "reporter" already.
func authorBoard(t *testing.T) (*httptest.Server, *store.Store, *sess) {
	t.Helper()
	srv, st, admin, _ := rightsBoard(t)
	files, err := store.NewFiles(t.TempDir(), 1024, time.Hour)
	store.Must(t, err)
	st.Files = files
	admin.want(t, "PUT", "/api/v1/projects/infra/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	return srv, st, admin
}

func createdBy(t *testing.T, srv *httptest.Server, token string, body map[string]any) int64 {
	t.Helper()
	body["title"], body["project"] = "a", "infra"
	code, out := withToken(t, srv, token, "POST", "/api/v1/issues", body)
	if code != 201 {
		t.Fatalf("create: %d %s", code, out)
	}
	var x struct{ ID int64 }
	json.Unmarshal(out, &x)
	return x.ID
}

func authorOf(t *testing.T, st *store.Store, id int64) string {
	t.Helper()
	var who string
	store.Must(t, st.DB.QueryRow(`SELECT COALESCE((SELECT u.author FROM users u WHERE u.id = t.author_id), '') FROM tasks t WHERE t.id = ?`, id).Scan(&who))
	return who
}

func TestAuthorRightsMatrix(t *testing.T) {
	srv, st, admin := authorBoard(t)
	for _, c := range []struct {
		role       string
		own, other bool // may edit
		comment    bool
		create     bool
	}{
		{"reporter", true, false, true, true},
		{"contributor", true, false, true, true},
		{"developer", true, true, true, true},
		{"administrator", true, true, true, true},
		{"viewer", false, false, false, false},
	} {
		t.Run(c.role, func(t *testing.T) {
			name := "bot-" + c.role
			tok, id := agentWithRole(t, srv, admin, name, "developer")
			own := createdBy(t, srv, tok, map[string]any{})
			if who := authorOf(t, st, own); who != name {
				t.Fatalf("author %q, want %q", who, name)
			}
			other, _ := made(t, admin, map[string]any{})
			setRole(t, admin, "infra", id, c.role)
			for target, ok := range map[int64]bool{own: c.own, other: c.other} {
				path := fmt.Sprintf("/api/v1/issues/%d", target)
				check := func(what, method, p string, body any, want int, allowed bool) {
					t.Helper()
					code, out := withToken(t, srv, tok, method, p, body)
					if !allowed {
						want = 403
					}
					if code != want {
						t.Errorf("%s own=%v: %d, want %d %s", what, target == own, code, want, out)
					}
				}
				check("title", "PATCH", path, map[string]any{"title": "b"}, 200, ok)
				check("checklist", "PATCH", path, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []any{map[string]any{"text": "x"}}}}}, 200, ok)
				check("worklog", "POST", path+"/worklog", map[string]any{"hours": 1}, 201, ok)
				check("link", "POST", path+"/links", map[string]any{"type": "relates_to", "to": own + other - target}, 200, c.other || c.own)
				check("bulk", "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{target}, "add_labels": []string{"t"}, "create_labels": true}, 200, ok)
				check("command", "POST", "/api/v1/command", map[string]any{"ids": []int64{target}, "command": "estimate 1"}, 200, ok)
				check("comment", "POST", path+"/comments", map[string]any{"text": "c"}, 201, c.comment)
				if code, out := attachFile(t, srv, tok, path+"/attachments"); (code == 201) != ok {
					t.Errorf("attach own=%v: %d %s", target == own, code, out)
				}
				if done, text := mcpTool(t, srv, tok, "update_task", map[string]any{"id": target, "title": "by mcp"}); done != ok {
					t.Errorf("MCP edit own=%v: %v %s", target == own, done, text)
				}
				if done, text := mcpTool(t, srv, tok, "log_work", map[string]any{"id": target, "hours": 1}); done != ok {
					t.Errorf("MCP log_work own=%v: %v %s", target == own, done, text)
				}
				code, out := withToken(t, srv, tok, "PATCH", path, map[string]any{"priority": "P0"})
				if want := c.role == "developer" || c.role == "administrator"; (code == 200) != want {
					t.Errorf("plan own=%v: %d %s", target == own, code, out)
				}
			}
			code, out := withToken(t, srv, tok, "POST", "/api/v1/issues", map[string]any{"title": "new", "project": "infra"})
			if (code == 201) != c.create {
				t.Errorf("create: %d %s", code, out)
			}
			// a subtask under somebody else's issue needs only comment there, as linking one's own does
			code, out = withToken(t, srv, tok, "POST", "/api/v1/issues", map[string]any{"title": "sub", "project": "infra", "type": "subtask", "parent": fmt.Sprint(other)})
			if (code == 201) != c.create {
				t.Errorf("create under another's: %d %s", code, out)
			}
		})
	}
}

func TestAuthorRightsFollowTheProject(t *testing.T) {
	srv, _, admin := authorBoard(t)
	tok, id := agentWithRole(t, srv, admin, "bot-rep", "reporter")
	own := createdBy(t, srv, tok, map[string]any{})
	path := fmt.Sprintf("/api/v1/issues/%d", own)
	if code, out := withToken(t, srv, tok, "PATCH", path, map[string]any{"title": "b"}); code != 200 {
		t.Fatalf("own: %d %s", code, out)
	}
	admin.want(t, "PATCH", path, map[string]any{"project": "docs"}, 200)
	for role, want := range map[string]int{"": 404, "viewer": 403, "reporter": 200} {
		setRole(t, admin, "docs", id, role)
		if code, out := withToken(t, srv, tok, "PATCH", path, map[string]any{"title": "c"}); code != want {
			t.Errorf("moved, role %q: %d, want %d %s", role, code, want, out)
		}
	}
}

func TestAuthorOfSharedTokenAndImportAndMerge(t *testing.T) {
	srv, st, admin := authorBoard(t)
	agentWithRole(t, srv, admin, "bot-one", "reporter")
	_, two := agentWithRole(t, srv, admin, "bot-two", "reporter")
	sign := func(author string) int64 {
		t.Helper()
		code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "author": author})
		if code != 201 {
			t.Fatalf("%d %s", code, out)
		}
		var x struct{ ID int64 }
		json.Unmarshal(out, &x)
		return x.ID
	}
	a := sign("bot-one")
	if who := authorOf(t, st, a); who != "bot-one" {
		t.Errorf("shared token: %q", who)
	}
	one := userByAuthor(t, admin, "bot-one")
	// a merge needs no live token
	_, err := st.DB.Exec(`UPDATE api_tokens SET revoked_at = now()`)
	store.Must(t, err)
	admin.want(t, "POST", "/api/v1/agents/cleanup", map[string]any{"action": "merge", "ids": []int64{one.ID}, "into": two}, 200)
	if who := authorOf(t, st, a); who != "bot-two" {
		t.Errorf("after the merge: %q", who)
	}
	if who := authorOf(t, st, sign("bot-one")); who != "bot-two" {
		t.Errorf("signed by the merged name: %q", who)
	}
}

func TestAuthorColumnInTheInterface(t *testing.T) {
	_, st, admin := authorBoard(t)
	page := string(admin.want(t, "GET", "/settings/permissions", nil, 200))
	for perm, want := range map[string]bool{"edit": true, "transition": true, "comment": true, "take": true, "plan": true,
		"browse": false, "create": false, "assign": false, "delete": false, "manage_sprints": false, "administer": false} {
		if strings.Contains(page, `name="`+perm+`:@author"`) != want {
			t.Errorf("cell for %s", perm)
		}
	}
	admin.want(t, "PATCH", "/api/v1/roles/@author", map[string]any{"name": "x"}, 409)
	admin.want(t, "DELETE", "/api/v1/roles/@author", nil, 409)
	u, s := newUser(t, admin, "vera")
	admin.want(t, "PUT", "/api/v1/projects/infra/access/members",
		map[string]any{"subject_kind": "user", "subject": fmt.Sprint(u.ID), "role": "@author"}, 400)
	if _, err := st.DB.Exec(fmt.Sprintf(`INSERT INTO project_role_members(project, user_id, role) VALUES ('docs', %d, '@author')`, u.ID)); err == nil {
		t.Error("the database took a member of @author")
	}
	if out := admin.want(t, "GET", "/api/v1/roles", nil, 200); strings.Contains(string(out), "@author") {
		t.Errorf("listed among roles: %s", out)
	}

	setRole(t, admin, "infra", u.ID, "reporter")
	var mine struct{ ID int64 }
	json.Unmarshal(s.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra"}, 201), &mine)
	other, _ := made(t, admin, map[string]any{})
	for _, id := range []int64{mine.ID, other} {
		admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"status": "in_progress"}, 200)
	}
	for _, path := range []string{"/?project=infra", "/search?jql=project+%3D+infra"} {
		page := string(s.want(t, "GET", path, nil, 200))
		pick := func(id int64) bool {
			return regexp.MustCompile(fmt.Sprintf(`class="pick( csel)?" value="%d"`, id)).MatchString(page)
		}
		if !pick(mine.ID) || pick(other) {
			t.Errorf("%s: pick boxes", path)
		}
	}
	card := func(id int64) string {
		var x struct{ Key string }
		json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &x)
		return string(s.want(t, "GET", "/browse/"+x.Key, nil, 200))
	}
	if strings.Contains(card(mine.ID), "data-readonly") || !strings.Contains(card(other), "data-readonly") {
		t.Error("card: read-only mark")
	}

	// an existing scheme with edit for the role: the preview says what is lost and what stays on created issues
	var sc struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/permission-schemes", map[string]any{"name": "Old",
		"grants": map[string][]string{"browse": {"reporter"}, "create": {"reporter"}, "edit": {"reporter"}}}, 201), &sc)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/scheme", map[string]any{"scheme": sc.ID}, 200)
	var p struct {
		Changes []struct {
			UserID       int64    `json:"user_id"`
			Lost         []string `json:"lost"`
			AuthorGained []string `json:"author_gained"`
		}
	}
	json.Unmarshal(admin.want(t, "PUT", "/api/v1/projects/infra/access/scheme", map[string]any{"scheme": 0, "dry_run": true}, 200), &p)
	found := false
	for _, c := range p.Changes {
		if c.UserID == u.ID {
			found = slices.Contains(c.Lost, "edit") && slices.Contains(c.AuthorGained, "edit")
		}
	}
	if !found {
		t.Errorf("preview: %+v", p.Changes)
	}
}

// Whoever edits by role gets nothing extra from authorship: the parent's side still needs edit.
func TestAuthorRightsDoNotWidenARole(t *testing.T) {
	srv, _, admin := authorBoard(t)
	tok, id := agentWithRole(t, srv, admin, "bot-dev", "developer")
	other, _ := made(t, admin, map[string]any{})
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", other), map[string]any{"project": "docs"}, 200)
	setRole(t, admin, "docs", id, "reporter")
	body := map[string]any{"title": "new", "project": "infra", "blocked_by": []any{other}}
	if code, out := withToken(t, srv, tok, "POST", "/api/v1/issues", body); code != 403 {
		t.Errorf("blocked by an issue with comment only: %d %s", code, out)
	}
}

func TestReporterIsBuiltIn(t *testing.T) {
	_, _, admin := authorBoard(t)
	page := string(admin.want(t, "GET", "/settings/permissions", nil, 200))
	for key, builtin := range map[string]bool{"reporter": true, "contributor": false} {
		row := regexp.MustCompile(`(?s)data-role-key="` + key + `".*?</tr>`).FindString(page)
		if row == "" || strings.Contains(row, `class="pill"`) != builtin || strings.Contains(row, `data-do="role-delete"`) == builtin {
			t.Errorf("%s: %q", key, row)
		}
	}
	admin.want(t, "DELETE", "/api/v1/roles/reporter", nil, 409)
}

// The standard scheme on a viewer: the assignee works on the issue, the old author gets nothing without create.
func TestViewerAsAssigneeAndOldAuthor(t *testing.T) {
	srv, _, admin := authorBoard(t)
	tok, id := agentWithRole(t, srv, admin, "bot-view", "developer")
	old := createdBy(t, srv, tok, map[string]any{})
	setRole(t, admin, "infra", id, "viewer")
	mine, _ := made(t, admin, map[string]any{"assignee": "bot-view"})
	other, _ := made(t, admin, map[string]any{})
	for _, c := range []struct {
		name  string
		issue int64
		ok    bool
	}{{"assigned", mine, true}, {"old author", old, false}, {"another's", other, false}} {
		path := fmt.Sprintf("/api/v1/issues/%d", c.issue)
		for _, op := range []struct {
			right, method, path string
			body                map[string]any
			done                int
			own                 bool
		}{
			{"comment", "POST", path + "/comments", map[string]any{"text": "c"}, 201, true},
			{"edit", "PATCH", path, map[string]any{"title": "b"}, 200, true},
			{"transition", "PATCH", path, map[string]any{"status": "in_progress"}, 200, true},
			{"plan", "PATCH", path, map[string]any{"priority": "P0"}, 200, false},
			{"take", "PATCH", path, map[string]any{"assignee": ""}, 200, true},
		} {
			// dropping an issue nobody holds changes nothing
			if op.right == "take" && !c.ok {
				continue
			}
			want := 403
			if c.ok && op.own {
				want = op.done
			}
			if code, out := withToken(t, srv, tok, op.method, op.path, op.body); code != want {
				t.Errorf("%s, %s: %d, want %d %s", c.name, op.right, code, want, out)
			}
		}
	}
}
