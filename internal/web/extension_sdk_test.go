package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/extdev"
	"github.com/menkar-dev/doska/internal/store"
)

// boardAnswer makes the issue of a test case on the board and moves it, and reads what the rule said.
func (e *extEnv) boardAnswer(t *testing.T, ext string, c *extdev.Case) extdev.Answer {
	t.Helper()
	fact := c.Issue
	body := map[string]any{"title": "", "project": "infra"}
	body["title"], _ = fact["title"].(string)
	if body["title"] == "" {
		body["title"] = "made up"
	}
	for _, k := range []string{"type", "priority", "description", "assignee", "due"} {
		if v, ok := fact[k]; ok {
			body[k] = v
		}
	}
	var created struct{ ID int64 }
	if c.From == "" {
		// the board asks about a new issue that goes straight into a sprint; the request carries its facts
		sprint, _ := fact["sprint"].(string)
		e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": sprint}, 201)
		body["sprint"] = sprint
		for _, k := range []string{"estimate", "estimate_hours", "value"} {
			if v, ok := fact[k]; ok {
				body[k] = v
			}
		}
		e.useWith(t, ext, c.Settings)
		defer e.stop(t, ext, c.Settings)
		code := map[string]int{"pass": 201, "warn": 409, "refuse": 400}[c.Want]
		return answerOf(t, e.owner.want(t, "POST", "/api/v1/issues", body, code), c.Want)
	}
	start := c.Board.Statuses[0].Key
	body["status"] = start
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/v1/issues", body, 201), &created))
	at := fmt.Sprintf("/api/v1/issues/%d", created.ID)
	if c.From != start {
		e.owner.want(t, "PATCH", at, map[string]any{"status": c.From, "ack_warnings": true}, 200)
	}
	exec := func(query string, args ...any) {
		_, err := e.st.DB.Exec(query, args...)
		store.Must(t, err)
	}
	for column, key := range map[string]string{"points": "estimate", "hours": "estimate_hours", "value": "value"} {
		if v, ok := fact[key]; ok {
			exec(fmt.Sprintf(`UPDATE tasks SET %s = ? WHERE id = ?`, column), v, created.ID)
		}
	}
	custom := map[string]any{}
	if f, ok := fact["fields"].(map[string]any); ok {
		for k, v := range f {
			custom[k] = v
		}
	}
	if lists, ok := fact["checklists"].(map[string]any); ok {
		for name, v := range lists {
			custom["cf_"+name] = v
		}
	}
	if len(custom) > 0 {
		raw, err := json.Marshal(custom)
		store.Must(t, err)
		exec(`UPDATE tasks SET custom = ? WHERE id = ?`, string(raw), created.ID)
	}
	if labels, ok := fact["labels"].([]any); ok {
		e.owner.want(t, "PATCH", at, map[string]any{"tags": labels, "create_labels": true}, 200)
	}
	if n, ok := fact["blockers_open"].(int64); ok {
		for range n {
			e.owner.want(t, "POST", at+"/links", map[string]any{"type": "blocked_by", "to": e.card(t, "blocker")}, 200)
		}
	}
	if pulls, ok := fact["pulls"].([]any); ok {
		var repo int64
		store.Must(t, e.st.DB.QueryRow(`INSERT INTO git_repos(project, prefix, hash, created_at) VALUES ('infra', ?, 'x', now()) RETURNING id`,
			fmt.Sprint("made-up-", created.ID)).Scan(&repo))
		for i, v := range pulls {
			p := map[string]any{"number": int64(i + 1), "state": "open", "tests": ""}
			for k, x := range v.(map[string]any) {
				p[k] = x
			}
			exec(`INSERT INTO git_remotes(repo_id) VALUES (?) ON CONFLICT DO NOTHING`, repo)
			exec(`INSERT INTO git_pulls(repo_id, number, title, state, tests, branch, head) VALUES (?, ?, '', ?, ?, '', '')`,
				repo, p["number"], p["state"], p["tests"])
			exec(`INSERT INTO git_pull_links(repo_id, number, task_id) VALUES (?, ?, ?)`, repo, p["number"], created.ID)
		}
	}
	e.useWith(t, ext, c.Settings)
	defer e.stop(t, ext, c.Settings)
	code := map[string]int{"pass": 200, "warn": 409, "refuse": 400}[c.Want]
	return answerOf(t, []byte(e.move(t, created.ID, c.To, false, code)), c.Want)
}

func (e *extEnv) useWith(t *testing.T, ext string, settings map[string]any) {
	t.Helper()
	e.owner.want(t, "PUT", "/api/v1/projects/infra/extensions/"+ext, map[string]any{"on": true, "settings": settings}, 200)
}

// stop also puts the settings of a case back to their defaults.
func (e *extEnv) stop(t *testing.T, ext string, settings map[string]any) {
	t.Helper()
	reset := map[string]any{}
	for k := range settings {
		reset[k] = nil
	}
	e.owner.want(t, "PUT", "/api/v1/projects/infra/extensions/"+ext, map[string]any{"on": false, "settings": reset}, 200)
}

func answerOf(t *testing.T, body []byte, kind string) extdev.Answer {
	t.Helper()
	var v struct {
		Refused []struct{ Text string }
		Unmet   []struct{ Items []string }
	}
	store.Must(t, json.Unmarshal(body, &v))
	a := extdev.Answer{Kind: kind}
	switch {
	case kind == "refuse" && len(v.Refused) == 1:
		a.Text = v.Refused[0].Text
	case kind == "warn" && len(v.Unmet) == 1:
		a.Text = strings.Join(v.Unmet[0].Items, "")
	case kind != "pass":
		t.Fatalf("no answer of the rule in %s", body)
	}
	return a
}

// The same cases get the same answers from `doska ext test` and from the board, the package being what `ext pack` makes.
func TestExtensionRunnerAnswersAsTheBoard(t *testing.T) {
	probe := filepath.Join(t.TempDir(), "probe")
	for name, text := range map[string]string{
		"manifest.json": `{"id":"probe","name":"Probe","version":"1","api":1}`,
		// everything but the key, which a board numbers by itself
		"main.lua": `local function s(v)
  if type(v) ~= "table" then return tostring(v) end
  local names, out = {}, {}
  for n in pairs(v) do names[#names + 1] = n end
  table.sort(names)
  for _, n in ipairs(names) do out[#out + 1] = s(v[n]) end
  return "(" .. table.concat(out, " ") .. ")"
end
doska.rule.status(function(e)
  e.issue.key = nil
  return doska.refuse(s({ e.issue, e.from, e.to, e.who }))
end)`,
		"tests/rule.lua": `-- a workflow with a queue: only into it is a new issue asked about
board { project = "infra", statuses = {
  { key = "todo", label = "Backlog", category = "backlog" }, { key = "ready", label = "To Do", category = "active" },
  { key = "in_progress", label = "In Progress", category = "active" }, { key = "done", label = "Done", category = "done" } } }
test("a full issue", { from = "ready", to = "in_progress", who = "owner", want = "refuse", issue = {
  type = "bug", title = "Full", description = "d", priority = "P1", assignee = "owner", due = "2030-01-02",
  estimate = 5, estimate_hours = 2, value = 3, labels = { "zeta", "api" }, blockers_open = 2,
  fields = { cf_size = 4 }, checklists = { dor = { { text = "a", required = true, done = true } } },
  pulls = { { number = 4, tests = "failed" }, { number = 9, state = "merged" } } } })
test("an empty issue", { from = "in_progress", to = "done", who = "owner", want = "refuse",
  issue = { title = "made up" } })
test("a new issue", { from = "", to = "ready", who = "owner", want = "refuse",
  issue = { title = "made up", sprint = "Sprint 1", estimate = 1, estimate_hours = 0.5 } })`,
	} {
		p := filepath.Join(probe, filepath.FromSlash(name))
		store.Must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		store.Must(t, os.WriteFile(p, []byte(text), 0o644))
	}
	for _, dir := range []string{probe, "../../examples/extensions/tests-first", "../../examples/extensions/estimate-to-start"} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			e := newExtEnv(t)
			if dir != probe {
				// the examples are written for the process of a new board
				st := store.OpenNewBoard(t)
				store.FreeStandardWorkflow(t, st)
				srv := usersServerOn(t, st, "infra")
				e = &extEnv{srv, st, mustLogin(t, srv, "owner", "owner-password-1")}
			}
			built, err := extdev.Build(dir)
			store.Must(t, err)
			e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": built.Zip}, 200)
			cases, err := extdev.Cases(dir)
			store.Must(t, err)
			for _, c := range cases {
				here, err := extdev.Run(built, c)
				store.Must(t, err)
				if here.Kind != c.Want {
					t.Errorf("%s: the runner says %+v", c.Name, here)
					continue
				}
				if there := e.boardAnswer(t, built.Package.ID, c); there != here {
					t.Errorf("%s:\nrunner %+v\nboard  %+v", c.Name, here, there)
				}
			}
		})
	}
}
