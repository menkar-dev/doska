package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/store"
)

func (e *extEnv) checks(t *testing.T, version, script string) {
	t.Helper()
	files := map[string]string{
		"manifest.json": fmt.Sprintf(`{"id":"flow","name":"Flow","version":%q,"api":1,"points":["validate"],
			"settings":[{"key":"who","title":{"en":"Lead","ru":"Ведущий"},"type":"text","default":"owner"}]}`, version),
		"main.lua": script,
	}
	e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": zipOf(t, files)}, 200)
}

func (e *extEnv) sprint(t *testing.T, name string) int64 {
	t.Helper()
	var v struct{ ID int64 }
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": name}, 201), &v))
	return v.ID
}

func has(t *testing.T, what, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s lacks %s: %s", what, w, out)
		}
	}
}

func TestChecksOfEveryEvent(t *testing.T) {
	e := newExtEnv(t)
	e.checks(t, "1.0.0", `
doska.validate "title" { event = "create", type = "bug", need = { assignee = true }, say = "A bug needs an assignee" }
doska.validate "planned" { event = "sprint.enter", need = { estimate = true }, answer = "warn", say = "{issue} enters {sprint} without an estimate" }
doska.validate "kept" { event = "sprint.leave", why = { "removed", "moved" }, label = "promised", stop = true, say = "{issue} was promised in {sprint}" }
doska.validate "start" { event = "status", to = "in_progress", assignee = "@settings.who", stop = true, say = "{assignee} starts nothing" }`)
	e.use(t, "flow", "infra", false)
	e.sprint(t, "First")
	e.sprint(t, "Second")
	before := luarule.Starts()

	out := string(e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "b", "project": "infra", "type": "bug"}, 400))
	has(t, "create", out, `"code":"err.ext.refused"`, "cannot be created", `"event":"create"`, "A bug needs an assignee", `"rules":["flow/title"]`)

	id := e.card(t, "plan me")
	path := fmt.Sprintf("/api/v1/issues/%d", id)
	out = string(e.owner.want(t, "PATCH", path, map[string]any{"sprint": "First"}, 409))
	has(t, "enter", out, "enters First without an estimate", `"rules":["flow/planned"]`)
	e.owner.want(t, "PATCH", path, map[string]any{"sprint": "First", "ack_warnings": true, "tags": []string{"promised"}, "create_labels": true}, 200)
	has(t, "history", e.history(t, id), "Made despite a warning of Flow / planned")

	other := e.card(t, "there and back")
	path2 := fmt.Sprintf("/api/v1/issues/%d", other)
	var moved struct {
		UpdatedAt string `json:"updated_at"`
	}
	e.owner.want(t, "PATCH", path2, map[string]any{"sprint": "First", "ack_warnings": true}, 200)
	store.Must(t, json.Unmarshal(e.owner.want(t, "GET", path2, nil, 200), &moved))
	e.owner.want(t, "POST", "/api/v1/issues/undo-move", map[string]any{"ids": []int64{other}, "if_updated_at": map[string]string{fmt.Sprint(other): moved.UpdatedAt}}, 200)

	for name, body := range map[string]map[string]any{"moved": {"sprint": "Second"}, "removed": {"sprint": ""}} {
		body["ack_warnings"] = true
		out = string(e.owner.want(t, "PATCH", path, body, 400))
		has(t, name, out, "cannot leave the sprint First", "was promised in First", `"event":"sprint.leave"`, `"rules":["flow/kept"]`)
	}
	e.owner.want(t, "PATCH", path, map[string]any{"assignee": "owner"}, 200)
	has(t, "start", e.move(t, id, "in_progress", false, 400), "owner starts nothing", `"rules":["flow/start"]`)

	if n := luarule.Starts() - before; n != 0 {
		t.Errorf("tables started the engine %d times", n)
	}
}

func TestCheckOfAnAgentAndDryRun(t *testing.T) {
	e := newExtEnv(t)
	e.checks(t, "1.0.0", `doska.validate "by" { event = "status", run = function(e) return doska.refuse("by " .. e.by .. " with " .. e.comment) end }`)
	e.use(t, "flow", "infra", false)
	id := e.card(t, "one")
	has(t, "a person", string(e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"status": "in_progress", "comment": "now"}, 400)), "by person with now")
	call := func(args map[string]any) string {
		args["author"] = "claude"
		_, out := mcpRaw(t, e.srv, usersToken, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "bulk_update", "arguments": args}})
		return out
	}
	for _, dry := range []bool{true, false} {
		has(t, fmt.Sprint("mcp, dry run ", dry), call(map[string]any{"ids": []int64{id}, "status": "in_progress", "dry_run": dry}), "by agent with", `flow/by`)
	}
}

// What was installed before the tables were kept is compiled as before, and the page says the script decides.
func TestPackageInstalledBeforeTheTables(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "gate", "1.0.0", byTitle)
	_, err := e.st.DB.Exec(`UPDATE extension_versions SET checks = ''`)
	store.Must(t, err)
	e.use(t, "gate", "infra", false)
	out := e.move(t, e.card(t, "refuse me"), "in_progress", false, 400)
	has(t, "refusal", out, "No pull request")
	if strings.Contains(out, `"rules"`) {
		t.Errorf("a rule without a name is named: %s", out)
	}
	has(t, "page", string(e.owner.want(t, "GET", "/settings/projects/infra", nil, 200)), "the script decides")
}

func TestProjectPageSaysTheRules(t *testing.T) {
	e := newExtEnv(t)
	e.checks(t, "1.0.0", `doska.validate "start" { event = "status", to = "in_progress", assignee = "@settings.who", need = { estimate = "points" }, say = "Estimate <it>" }`)
	before := luarule.Starts()
	page := func() string { return string(e.owner.want(t, "GET", "/settings/projects/infra", nil, 200)) }
	has(t, "page", page(), `data-ext-rule="flow/start"`, "the status changes, to “In Progress”, assignee: owner → needed: an estimate in points; otherwise the change is refused: “Estimate &lt;it&gt;”")
	e.owner.want(t, "PUT", "/api/v1/projects/infra/extensions/flow", map[string]any{"on": true, "settings": map[string]any{"who": "sam"}}, 200)
	has(t, "page", page(), "assignee: sam")
	has(t, "REST", string(e.owner.want(t, "GET", "/api/v1/projects/infra/extensions", nil, 200)), `"rule":"flow/start"`)

	e.owner.want(t, "PUT", "/api/v1/projects/infra/mode", map[string]any{"mode": "simple"}, 200)
	has(t, "a simple project", page(), "data-ext-asleep", "these rules sleep", "flow/start")
	e.owner.want(t, "PUT", "/api/v1/projects/infra/mode", map[string]any{"mode": "full"}, 200)
	if n := luarule.Starts() - before; n != 0 {
		t.Errorf("the page started the engine %d times", n)
	}
	id := e.card(t, "again")
	e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"assignee": "owner"}, 200)
	e.owner.want(t, "PUT", "/api/v1/projects/infra/extensions/flow", map[string]any{"on": true, "settings": map[string]any{"who": nil}}, 200)
	has(t, "after the return", e.move(t, id, "in_progress", false, 400), "Estimate <it>")
}

// A process without a queue: To Do is a backlog status and holds the issues of a sprint too. doska.rule.status is not
// asked about an issue created there, the events of its creation and of its sprint are.
func TestCreatedInASprintOfAProcessWithoutAQueue(t *testing.T) {
	e := newExtEnv(t)
	var wf struct{ ID int64 }
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/v1/workflows", noQueueFlow("Flat"), 201), &wf))
	e.owner.want(t, "POST", "/api/v1/projects", map[string]any{"key": "flat", "name": "Flat", "workflow_id": wf.ID}, 201)
	sprint := e.sprint(t, "First")
	e.checks(t, "1.0.0", `
doska.validate "made" { event = "create", to = { category = "backlog" }, stop = true, answer = "warn", say = "made in {to}, {sprint}" }
doska.validate "taken" { event = "sprint.enter", to = "to_do", need = { estimate = true }, answer = "warn", say = "taken into {sprint}" }
doska.validate "moved" { event = "status", stop = true, say = "no status has changed" }`)
	e.use(t, "flow", "flat", false)
	e.install(t, "old", "1.0.0", `return doska.refuse("no status has changed")`)
	e.use(t, "old", "flat", false)

	both := []string{"made in To Do, First", "taken into First", "flow/made", "flow/taken"}
	// "+" of a sprint's board sends the status of its column
	for name, body := range map[string]map[string]any{
		"by its name":                     {"sprint": "First"},
		"from the board, with the status": {"sprint": fmt.Sprint(sprint), "status": "to_do"},
	} {
		body["title"], body["project"] = name, "flat"
		has(t, name, string(e.owner.want(t, "POST", "/api/v1/issues", body, 409)), both...)
		body["ack_warnings"] = true
		has(t, name, string(e.owner.want(t, "POST", "/api/v1/issues", body, 201)), `"status":"to_do"`)
	}
	_, out := mcpRaw(t, e.srv, usersToken, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "create_task", "arguments": map[string]any{"title": "x", "project": "flat", "sprint": "First", "author": "claude"}}})
	has(t, "mcp", out, both...)
	out = string(e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "outside", "project": "flat"}, 409))
	if has(t, "outside a sprint", out, "made in To Do, —"); strings.Contains(out, "flow/taken") {
		t.Errorf("no sprint, and it is asked: %s", out)
	}
}

func TestTrialAndLatestAnswersOfTables(t *testing.T) {
	e := newExtEnv(t)
	script := `doska.validate "parts" { event = { "create", "status" }, to = { "todo", "in_progress" }, need = { subtasks = "closed" }, say = "{issue} has open parts" }
doska.validate "sprint" { event = "sprint.enter", stop = true, answer = "warn", say = "Into {sprint}" }`
	files := []edFile{{"manifest.json", `{"id":"flow","name":"Flow","version":"1.0.0","api":1,"points":["validate"]}`}, {"main.lua", script}}
	id := e.card(t, "whole")
	e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "part", "project": "infra", "parent": fmt.Sprint(id)}, 201)
	in := map[string]any{"files": files, "issue": fmt.Sprint(id), "to": "in_progress"}
	has(t, "a move", e.try(t, e.owner, in, 200), `"answer":"refuse"`, "has open parts", `"event":"status"`)
	in["new"], in["to"] = true, "todo"
	has(t, "a new issue in the backlog", e.try(t, e.owner, in, 200), `"answer":"refuse"`, `"event":"create"`)

	e.checks(t, "1.0.0", script)
	e.use(t, "flow", "infra", false)
	e.sprint(t, "First")
	e.move(t, id, "in_progress", false, 400)
	e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"sprint": "First"}, 409)
	var d struct {
		Answers []struct{ From, To, Answer string }
	}
	store.Must(t, json.Unmarshal(e.owner.want(t, "GET", "/api/v1/extensions/flow", nil, 200), &d))
	if got := fmt.Sprint(d.Answers); got != "[{  warn} {todo in_progress refuse}]" {
		t.Errorf("the answers: %s", got)
	}
}
