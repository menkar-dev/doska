package web

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// A member of one project and a launch token narrowed to it; both may administer it. "zebra" is closed to them.
var zebraName = "Quokka works"

type oneProject struct {
	*launchEnv
	actors []oneProjectActor
	// of the closed project, as the store derived it
	prefix string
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
	store.Must(t, e.st.DB.QueryRow(`SELECT prefix FROM projects WHERE key = 'zebra'`).Scan(&e.prefix))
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

// foreign returns what in text gives away the closed project or one of the given issues in it, "" if nothing.
func (e *oneProject) foreign(text string, ids ...int64) string {
	marks := []string{"zebra", "walrus", "quokka", `\b` + regexp.QuoteMeta(e.prefix) + `-\d+`}
	for _, id := range ids {
		marks = append(marks, fmt.Sprintf(`#%d\b`, id))
	}
	re := regexp.MustCompile(`(?i)` + strings.Join(marks, "|"))
	if at := re.FindStringIndex(text); at != nil {
		return text[max(0, at[0]-80):min(len(text), at[1]+80)]
	}
	return ""
}

func (e *oneProject) named(text string, ids ...int64) bool { return e.foreign(text, ids...) != "" }

func TestForeignMarksAreDetected(t *testing.T) {
	e := newOneProject(t)
	id := e.card(t, "zebra", "plain title")
	task, err := e.st.Get(context.Background(), id)
	store.Must(t, err)
	key := task.Key
	if !strings.HasPrefix(key, e.prefix+"-") {
		t.Fatalf("key %s, prefix %s", key, e.prefix)
	}
	for _, text := range []string{"blocked by " + key, strings.ToLower(key), fmt.Sprintf("parent #%d", id)} {
		if !e.named(text, id) {
			t.Errorf("not detected: %q", text)
		}
		for _, args := range []map[string]any{{"project": "zebra"}, {"jql": "project = zebra"}} {
			if e.leak([]byte("zebra "+text), args, id) == "" {
				t.Errorf("not detected with %v: %q", args, text)
			}
		}
	}
	if found := e.leak([]byte(fmt.Sprintf(`project "zebra": #%d not found`, id)), map[string]any{"project": "zebra", "id": id}, id); found != "" {
		t.Errorf("the caller's own words: %q", found)
	}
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
			if ok && !strings.Contains(text, "forbidden") || e.named(text, parent) {
				t.Errorf("%s %s: ok=%v %s", a.name, tool, ok, text)
			}
		}
		if ok, text := mcpTool(t, e.srv, a.token, "update_task", map[string]any{"id": child, "parent": fmt.Sprint(mine)}); ok || e.named(text, parent) {
			t.Errorf("%s moves it to another parent: ok=%v %s", a.name, ok, text)
		}
		if a.rest {
			for path, body := range map[string]map[string]any{
				fmt.Sprintf("PATCH /api/v1/issues/%d", child): {"parent": "none"},
				"POST /api/v1/issues/bulk":                    {"ids": []int64{child}, "parent": "none"},
			} {
				method, url, _ := strings.Cut(path, " ")
				if code, out := withToken(t, e.srv, a.token, method, url, body); code != 403 || e.named(string(out), parent) {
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
			if _, err := e.st.CreateProject(context.Background(), store.ProjectInput{Key: "glass", Author: "test"}); err != nil {
				t.Fatal(err)
			}
			for _, n := range []string{"bot-one", "bot-dev-1"} {
				setRole(t, e.admin, "glass", int64(e.count(t, fmt.Sprintf(`SELECT id FROM users WHERE author = '%s'`, n))), "viewer")
			}
			// a launch token sees nothing outside its project
			sees := i != 1
			viewed := e.card(t, "glass", "marked there")
			mine, foreign := e.card(t, "infra", "marked here"), e.card(t, "zebra", "walrus marked")
			for _, id := range []int64{mine, foreign, viewed} {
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
			if e.named(out, foreign) || regexp.MustCompile(fmt.Sprintf(`id\\?"\s*:\s*%d\b`, foreign)).MatchString(out) {
				t.Errorf("the answer names it: %s", out)
			}
			task, err := e.st.Get(context.Background(), viewed)
			store.Must(t, err)
			if strings.Contains(out, "adopted_skipped") != sees || strings.Contains(out, task.Key) != sees {
				t.Errorf("left behind, visible=%v: %s", sees, out)
			}
			if !task.NextSprint || task.SprintID != nil {
				t.Errorf("the viewed issue changed: %+v", task)
			}
			// whoever may plan them still takes them into the planned sprint
			for _, id := range []int64{viewed, foreign} {
				e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"sprint": "next"}, 200)
			}
			if n := e.count(t, `SELECT COUNT(*) FROM tasks WHERE sprint IS NOT NULL AND next_sprint = 0`); n != 3 {
				t.Errorf("in the sprint: %d", n)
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
			if ok || e.named(text) || strings.Contains(text, "other") {
				t.Errorf("%s %s: ok=%v %s", a.name, tool, ok, text)
			}
		}
		if a.rest {
			code, out := withToken(t, e.srv, a.token, "PATCH", fmt.Sprintf("/api/v1/issues/%d", mine), map[string]any{"project": ""})
			if code < 400 || e.named(string(out)) || strings.Contains(string(out), "other") {
				t.Errorf("%s REST: %d %s", a.name, code, out)
			}
		}
	}
	out := e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", mine), map[string]any{"project": ""}, 400)
	if !strings.Contains(string(out), "zebra") {
		t.Errorf("the owner no longer sees the list: %s", out)
	}
}

// A parent in a project the writer sees: detaching asks what unlinking asks.
func TestDetachFromAVisibleParent(t *testing.T) {
	srv, st, admin, _ := assigneeBoard(t, "edit")
	ctx := context.Background()
	dev, devID := agentWithRole(t, srv, admin, "bot-dev", "developer")
	crew, crewID := agentWithRole(t, srv, admin, "bot-crew", "crew")
	for _, c := range []struct {
		name, token, assignee, inDocs string
		id                            int64
		ok                            bool
	}{
		{"viewer of the parent's project", dev, "", "viewer", devID, false},
		{"own issue, only views the parent", crew, "bot-crew", "viewer", crewID, false},
		{"own issue, may comment on the parent", crew, "bot-crew", "crew", crewID, true},
		{"somebody else's issue", crew, "somebody", "crew", crewID, false},
	} {
		setRole(t, admin, "docs", c.id, c.inDocs)
		parent, _ := made(t, admin, map[string]any{"project": "docs"})
		child, path := made(t, admin, map[string]any{"assignee": c.assignee})
		store.Must(t, st.Link(ctx, parent, "parent_of", child, "test"))
		code, out := withToken(t, srv, c.token, "PATCH", path, map[string]any{"parent": "none"})
		if want := map[bool]int{true: 200, false: 403}[c.ok]; code != want {
			t.Errorf("%s: %d, want %d: %s", c.name, code, want, out)
		}
	}
}
