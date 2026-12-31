package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// issue creates one and gives its key; more goes over the plain task of the project infra.
func (e *extEnv) issue(t *testing.T, title string, more map[string]any) (int64, string) {
	t.Helper()
	body := map[string]any{"title": title, "project": "infra", "ack_warnings": true}
	for k, v := range more {
		body[k] = v
	}
	var v struct {
		ID  int64
		Key string
	}
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/v1/issues", body, 201), &v))
	return v.ID, v.Key
}

const neighbourRules = `
doska.validate "work_limit" {
  event = "status", to = "in_progress",
  run = function(e)
    local who, max = e.issue.assignee, 2
    if who == "" then return end
    local busy = doska.search("status = ? AND assignee = ?", e.to.key, who)
    if busy.total >= max then
      return doska.refuse(who .. " has " .. busy.total .. " in progress: " .. busy[1].key)
    end
  end,
}
doska.validate "subtasks_first" {
  event = "status", to = { category = "done" },
  run = function(e)
    local open, must = 0, nil
    for _, i in ipairs(doska.related(e.issue, "subtasks")) do
      if not i.closed then
        open = open + 1
        if not i.hidden and (i.priority == "P0" or i.priority == "P1") then must = must or i.key end
      end
    end
    if must then return doska.refuse("close " .. must .. " first") end
    if open > 0 then return doska.warn("open subtasks: " .. open) end
  end,
}`

func TestRulesOfNeighboursOnABoard(t *testing.T) {
	e := newExtEnv(t)
	e.checks(t, "1.0.0", neighbourRules)
	e.use(t, "flow", "infra", false)

	sam := map[string]any{"assignee": "sam"}
	var ids []int64
	var first string
	for i := range 4 {
		id, key := e.issue(t, fmt.Sprint("work ", i), sam)
		if ids = append(ids, id); i == 0 {
			first = key
		}
	}
	// one write: every issue sees the ones moved before it
	out := string(e.owner.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": ids[:3], "status": "in_progress"}, 400))
	has(t, "bulk", out, "sam has 2 in progress: "+first, "flow/work_limit")
	for _, id := range ids[:2] {
		e.move(t, id, "in_progress", false, 200)
	}
	has(t, "limit", e.move(t, ids[2], "in_progress", false, 400), "sam has 2 in progress: "+first)
	e.move(t, ids[0], "review", false, 200)
	e.move(t, ids[2], "in_progress", false, 200)

	parent, parentKey := e.issue(t, "parent", nil)
	_, low := e.issue(t, "small", map[string]any{"parent": parentKey})
	high, highKey := e.issue(t, "big", map[string]any{"parent": parentKey, "priority": "P1"})
	has(t, "an important subtask", e.move(t, parent, "done", true, 400), "close "+highKey+" first")
	e.move(t, high, "done", true, 200)
	has(t, "the other one "+low, e.move(t, parent, "done", false, 409), "open subtasks: 1", "flow/subtasks_first")
	e.move(t, parent, "done", true, 200)
	if n := e.count(t, `SELECT COUNT(*) FROM extension_errors`); n != 0 {
		t.Errorf("%d errors", n)
	}
}

// say puts what a script finds into the text of a refusal.
func (e *extEnv) say(t *testing.T, id int64, script string) string {
	t.Helper()
	var n int
	store.Must(t, e.st.DB.QueryRow(`SELECT COUNT(*) FROM extension_versions`).Scan(&n))
	e.checks(t, fmt.Sprintf("1.0.%d", n), `doska.validate "say" { event = "status", run = function(e) local s = "nil" `+script+` return doska.refuse("<" .. tostring(s) .. ">") end }`)
	e.use(t, "flow", "infra", true)
	out := e.move(t, id, "in_progress", false, 400)
	var v struct{ Error string }
	store.Must(t, json.Unmarshal([]byte(out), &v))
	return v.Error
}

func TestReadsSeeOneProject(t *testing.T) {
	e := newExtEnv(t)
	id, key := e.issue(t, "ours", map[string]any{"tags": []string{"api"}, "create_labels": true, "estimate": 3})
	secret, secretKey := e.issue(t, "Hidden plan", map[string]any{"project": "other", "priority": "P0", "assignee": "sam"})
	link := func(from int64, kind string, to int64) {
		e.owner.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/links", from), map[string]any{"type": kind, "to": to}, 200)
	}
	link(id, "relates_to", secret)
	link(id, "parent", secret)
	near, nearKey := e.issue(t, "near me", map[string]any{"assignee": "sam"})
	link(near, "blocks", id)

	fields := `local function all(i) local n = {} for k, v in pairs(i) do n[#n + 1] = k .. "=" .. tostring(v) end table.sort(n) return table.concat(n, " ") end `
	for name, x := range map[string]struct{ script, want string }{
		"itself":               {`local i = doska.issue(e.issue.key) s = i.key .. " " .. i.status.key .. " " .. i.labels[1] .. " " .. i.estimate .. tostring(i.description)`, key + " todo api 3nil"},
		"foreign":              {`s = doska.issue("` + secretKey + `")`, "nil"},
		"nowhere":              {`s = doska.issue("NOPE-77")`, "nil"},
		"not a key":            {`s = doska.issue("what?")`, "nil"},
		"related to none":      {`s = #doska.related({ key = "what?" }, "blocks")`, "0"},
		"no key":               {`s = doska.issue(e.issue.parent)`, "nil"},
		"foreign neighbour":    {fields + `s = all(doska.related(e.issue, "relates_to")[1])`, "closed=false hidden=true"},
		"foreign subtask":      {fields + `s = all(doska.related(e.issue, "subtasks")[1])`, "closed=false hidden=true"},
		"of the hidden one":    {`s = #doska.related(doska.related(e.issue, "relates_to")[1], "relates_to")`, "0"},
		"blocked by":           {`s = doska.related(e.issue, "blocked_by")[1].key .. #doska.related(e.issue, "blocks")`, nearKey + "0"},
		"of a neighbour":       {`s = doska.related(doska.related(e.issue, "blocked_by")[1], "blocks")[1].key`, key},
		"search":               {`local f = doska.search("assignee = sam") s = f.total .. #f .. f[1].key`, "11" + nearKey},
		"foreign by name":      {`s = doska.search("project = other OR project = infra ORDER BY key").total`, "does not exist"},
		"foreign by key":       {`s = doska.search("key = ?", "` + secretKey + `").total`, "0"},
		"through OR":           {`s = doska.search("assignee = sam) OR (priority = P0").total`, "doska.search"},
		"a value is a value":   {`s = doska.search("assignee = ?", "sam OR project = other").total`, "0"},
		"me is a name":         {`s = doska.search("assignee = ?", "me").total`, "0"},
		"numbers":              {`s = doska.search("estimate >= ? AND label in (?, ?)", 3, "api", "none").total`, "1"},
		"no such parent":       {`s = doska.search("parent = ?", "OTH-999").total`, "doska.search"},
		"foreign parent":       {`s = doska.search("parent = ?", "` + secretKey + `").total`, "doska.search"},
		"all":                  {`s = doska.search("").total`, "2"},
		"text":                 {`s = doska.search("title ~ plan").total`, "does not search by text"},
		"too few values":       {`s = doska.search("assignee = ? AND type = ?", "x").total`, "2 question marks and 1 values"},
		"too many values":      {`s = doska.search("assignee = x", "x").total`, "0 question marks and 1 values"},
		"unknown status":       {`s = doska.search("status = nowhere").total`, "main.lua:1: doska.search"},
		"not JQL":              {`s = doska.search("status ==").total`, "main.lua:1: doska.search"},
		"a wrong kind":         {`s = doska.related(e.issue, "subtask")`, `did you mean "subtasks"?`},
		"too many reads":       {`for i = 1, 11 do pcall(doska.issue, "X-1") end s = "went on"`, "at most 10 times"},
		"ten of them":          {`for i = 1, 10 do doska.issue("X-1") end s = "went on"`, "<went on>"},
		"an error of the db":   {`s = doska.search("sprintCount > 2147483647 AND estimate > 2147483647").total`, "<0>"},
		"caught by the script": {`local ok = pcall(doska.search, "status = nowhere") s = ok`, "<false>"},
	} {
		if got := e.say(t, id, x.script); !strings.Contains(got, x.want) {
			t.Errorf("%s: %s, want %s", name, got, x.want)
		}
		if got := e.count(t, `SELECT COUNT(*) FROM extension_errors WHERE reason LIKE '%Hidden plan%'`); got != 0 {
			t.Errorf("%s: the title of the hidden issue is in the log", name)
		}
		// the extension is turned off after five errors in a row
		_, err := e.st.DB.Exec(`UPDATE extensions SET fails = 0`)
		store.Must(t, err)
	}
}

// A read that runs out of time breaks the rule and not the write around it.
func TestSlowReadLeavesTheWriteAlive(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "one")
	e.checks(t, "1.0.0", `doska.validate "slow" { event = "status", run = function(e) doska.search("assignee = x") return doska.refuse("no") end }`)
	e.use(t, "flow", "infra", false)
	real := store.CompileRuleJQL
	t.Cleanup(func() { store.CompileRuleJQL = real })
	store.CompileRuleJQL = func(ctx context.Context, q store.Querier, jql string, values []string, now time.Time) (*store.JQLQuery, error) {
		return &store.JQLQuery{Where: "(SELECT pg_sleep(5)) IS NOT NULL"}, nil
	}
	many := func(ctx context.Context, q store.Querier, jql string, values []string, now time.Time) (*store.JQLQuery, error) {
		for range 1000 { // small ones, as for a long list of keys
			var s string
			if err := q.QueryRowContext(ctx, `SELECT pg_sleep(0.01)::text`).Scan(&s); err != nil {
				return nil, err
			}
		}
		return &store.JQLQuery{}, nil
	}
	at := time.Now()
	e.move(t, id, "in_progress", true, 200)
	if took := time.Since(at); took > 2*time.Second {
		t.Errorf("the write waited for %v", took)
	}
	has(t, "history", e.history(t, id), "50")
	if n := e.count(t, `SELECT COUNT(*) FROM tasks t JOIN task_state s ON s.task_id = t.id WHERE t.id = ? AND s.status_key = 'in_progress'`, id); n != 1 {
		t.Error("the write is lost")
	}
	store.CompileRuleJQL = many
	at = time.Now()
	e.move(t, id, "review", true, 200)
	if took := time.Since(at); took > 2*time.Second {
		t.Errorf("the write waited for many small reads: %v", took)
	}
}

func TestTrialReadsNeighbours(t *testing.T) {
	e := newExtEnv(t)
	_, key := e.issue(t, "whole", nil)
	e.issue(t, "part", map[string]any{"parent": key})
	files := []edFile{{"manifest.json", `{"id":"flow","name":"Flow","version":"1.0.0","api":1,"points":["validate"]}`},
		{"main.lua", `doska.validate "parts" { event = "status", run = function(e)
			local open = doska.pick(doska.related(e.issue, "subtasks"), { closed = false })
			if #open > 0 then return doska.warn("Open: " .. open[1].title) end end }`}}
	before := e.trace(t)
	got := e.try(t, e.owner, map[string]any{"files": files, "issue": key, "to": "in_progress"}, 200)
	has(t, "a trial", got, `"answer":"warn"`, "Open: part", `"test_differs":true`)
	if after := e.trace(t); after != before {
		t.Errorf("a trial has left a trace:\n%s\n%s", before, after)
	}
}
