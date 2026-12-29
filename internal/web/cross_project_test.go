package web

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// A member of one project and a launch token narrowed to it; both may administer it. "zebra" is closed to them.
var zebraName = "Quokka works"

type oneProject struct {
	*launchEnv
	actors []oneProjectActor
}

type oneProjectActor struct {
	name, token, author string
	rest                bool
}

func newOneProject(t *testing.T) *oneProject {
	t.Helper()
	e := &oneProject{launchEnv: newLaunchEnv(t)}
	if _, err := e.st.CreateProject(context.Background(), store.ProjectInput{Key: "zebra", Name: &zebraName, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := e.agent(t, "bot-one", "dev")
	setRole(t, e.admin, "infra", id, "administrator")
	member := issueToken(t, e.admin, id).Token
	bot := int64(e.count(t, `SELECT id FROM users WHERE author = 'bot-dev-1'`))
	setRole(t, e.admin, "infra", bot, "administrator")
	for _, p := range []string{"other", "zebra"} {
		setRole(t, e.admin, p, id, "")
		setRole(t, e.admin, p, bot, "")
	}
	e.actors = []oneProjectActor{{"member", member, "bot-one", true}, {"launch token", e.launchEnv.token(t), "bot-dev-1", false}}
	return e
}

func (e *oneProject) card(t *testing.T, project, title string) int64 {
	t.Helper()
	return store.Mk(t, e.st, title, func(n *store.NewTask) { n.Project = project })
}

// named reports whether the refusal gives away the closed project or the issue in it.
func named(text string, ids ...int64) bool {
	low := strings.ToLower(text)
	for _, m := range []string{"zebra", "walrus", "quokka"} {
		if strings.Contains(low, m) {
			return true
		}
	}
	for _, id := range ids {
		if strings.Contains(text, fmt.Sprintf("#%d", id)) {
			return true
		}
	}
	return false
}

func TestHiddenParentIsNotChanged(t *testing.T) {
	e := newOneProject(t)
	ctx := context.Background()
	parent := e.card(t, "zebra", "walrus parent")
	mine := e.card(t, "infra", "a second parent")
	for _, a := range e.actors {
		child := e.card(t, "infra", "child of "+a.name)
		if err := e.st.Link(ctx, parent, "parent_of", child, "test"); err != nil {
			t.Fatal(err)
		}
		before := boardState(t, e.st)
		for tool, args := range map[string]map[string]any{
			"update_task":   {"id": child, "parent": "none"},
			"bulk_update":   {"ids": []int64{child}, "parent": "none"},
			"apply_command": {"ids": []int64{child}, "command": "parent none"},
		} {
			ok, text := mcpTool(t, e.srv, a.token, tool, args)
			if ok && !strings.Contains(text, "forbidden") || named(text, parent) {
				t.Errorf("%s %s: ok=%v %s", a.name, tool, ok, text)
			}
		}
		if ok, text := mcpTool(t, e.srv, a.token, "update_task", map[string]any{"id": child, "parent": fmt.Sprint(mine)}); ok || named(text, parent) {
			t.Errorf("%s moves it to another parent: ok=%v %s", a.name, ok, text)
		}
		if a.rest {
			for path, body := range map[string]map[string]any{
				fmt.Sprintf("PATCH /api/v1/issues/%d", child): {"parent": "none"},
				"POST /api/v1/issues/bulk":                    {"ids": []int64{child}, "parent": "none"},
			} {
				method, url, _ := strings.Cut(path, " ")
				if code, out := withToken(t, e.srv, a.token, method, url, body); code != 403 || named(string(out), parent) {
					t.Errorf("%s %s: %d %s", a.name, path, code, out)
				}
			}
		}
		if after := boardState(t, e.st); after != before {
			t.Errorf("%s changed the board: %s → %s", a.name, before, after)
		}
		e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", child), map[string]any{"parent": "none"}, 200)
		if p := e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM task_links WHERE kind = 'parent' AND dst = %d`, child)); p != 0 {
			t.Errorf("the owner could not detach")
		}
	}
}

func TestNewSprintLeavesForeignMarkedIssues(t *testing.T) {
	for i, name := range []string{"member", "launch token", "member over REST"} {
		t.Run(name, func(t *testing.T) {
			e := newOneProject(t)
			mine, foreign := e.card(t, "infra", "marked here"), e.card(t, "zebra", "walrus marked")
			for _, id := range []int64{mine, foreign} {
				e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"sprint": "next"}, 200)
			}
			state := func() string {
				var s string
				q := fmt.Sprintf(`SELECT CAST(next_sprint AS TEXT) || ':' || CAST(COALESCE(sprint, 0) AS TEXT) || ':' || CAST(updated_at AS TEXT) ||
					':' || CAST((SELECT COUNT(*) FROM entries WHERE task_id = %d) AS TEXT) FROM tasks WHERE id = %d`, foreign, foreign)
				store.Must(t, e.st.DB.QueryRow(q).Scan(&s))
				return s
			}
			before := state()
			var out string
			if i < 2 {
				ok, text := mcpTool(t, e.srv, e.actors[i].token, "create_sprint", map[string]any{"name": "S1", "author": e.actors[i].author})
				if !ok {
					t.Fatal(text)
				}
				out = text
			} else {
				code, body := withToken(t, e.srv, e.actors[0].token, "POST", "/api/v1/sprints", map[string]any{"name": "S1"})
				if code != 201 {
					t.Fatalf("%d %s", code, body)
				}
				out = string(body)
			}
			if after := state(); after != before {
				t.Errorf("the foreign issue changed: %s → %s", before, after)
			}
			if named(out, foreign) {
				t.Errorf("the answer names it: %s", out)
			}
			if e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM tasks WHERE id = %d AND sprint IS NOT NULL`, mine)) != 1 {
				t.Errorf("own marked issue was not adopted")
			}
		})
	}
}

func TestNewSprintByOwnerAdoptsAll(t *testing.T) {
	e := newOneProject(t)
	for _, p := range []string{"infra", "zebra"} {
		e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", e.card(t, p, "marked")), map[string]any{"sprint": "next"}, 200)
	}
	e.admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201)
	if n := e.count(t, `SELECT COUNT(*) FROM tasks WHERE sprint IS NOT NULL`); n != 2 {
		t.Errorf("adopted %d", n)
	}
}

func TestEmptyProjectDoesNotListForeignKeys(t *testing.T) {
	e := newOneProject(t)
	mine := e.card(t, "infra", "mine")
	for _, a := range e.actors {
		for tool, args := range map[string]map[string]any{
			"update_task":    {"id": mine, "project": ""},
			"create_version": {"project": "", "name": "v1"},
			"create_task":    {"title": "x", "project": " "},
		} {
			ok, text := mcpTool(t, e.srv, a.token, tool, args)
			if ok || named(text) || strings.Contains(text, "other") {
				t.Errorf("%s %s: ok=%v %s", a.name, tool, ok, text)
			}
		}
		if a.rest {
			code, out := withToken(t, e.srv, a.token, "PATCH", fmt.Sprintf("/api/v1/issues/%d", mine), map[string]any{"project": ""})
			if code < 400 || named(string(out)) || strings.Contains(string(out), "other") {
				t.Errorf("%s REST: %d %s", a.name, code, out)
			}
		}
	}
	out := e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", mine), map[string]any{"project": ""}, 400)
	if !strings.Contains(string(out), "zebra") {
		t.Errorf("the owner no longer sees the list: %s", out)
	}
}
