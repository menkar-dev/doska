package extdev

import (
	"strings"
	"testing"
)

const neighbourBoard = `board {
  today = "2030-01-15",
  issues = {
    { key = "DEMO-1", status = "in_progress", assignee = "sam", labels = { "api" }, relates_to = { "DEMO-3" } },
    { key = "DEMO-2", status = "done", parent = "DEMO-1" },
    { key = "DEMO-3", status = "review", parent = "DEMO-1", priority = "P1", assignee = "sam", due = "2030-01-10", estimate = 5 },
    { key = "SECRET-1", project = "SECRET", status = "to_do", parent = "DEMO-1", blocks = { "DEMO-1" } },
  },
}
`

func reads(t *testing.T, script, tests string) (int, string) {
	t.Helper()
	dir := newExt(t)
	put(t, dir, "main.lua", `doska.validate "say" { event = "status", run = function(e) `+script+` end }`)
	put(t, dir, "tests/rule.lua", tests)
	return run("test", dir)
}

func TestNeighboursOfAMadeUpBoard(t *testing.T) {
	for script, want := range map[string]string{
		`local n = 0 for _, i in ipairs(doska.related(e.issue, "subtasks")) do if not i.closed then n = n + 1 end end s = n .. e.issue.subtasks_open`: "22",
		`local l = doska.related(e.issue, "subtasks") s = l[1].key .. tostring(l[2].hidden) .. tostring(l[2].key) .. l[3].key`:                        "DEMO-3truenilDEMO-2",
		`s = e.issue.assignee .. e.issue.blockers_open .. #doska.related(e.issue, "blocked_by")`:                                                      "sam11",
		`s = doska.related(doska.issue("DEMO-3"), "relates_to")[1].labels[1]`:                                                                         "api",
		`s = tostring(doska.issue("SECRET-1")) .. tostring(doska.issue("DEMO-9"))`:                                                                    "nilnil",
		`s = doska.search("assignee = ? AND status in (in_progress, 'Code Review')", "sam").total`:                                                    "2",
		`s = doska.search("NOT (assignee = sam OR statusCategory = done)").total`:                                                                     "0",
		`s = doska.search("assignee is empty AND parent = DEMO-1")[1].key`:                                                                            "DEMO-2",
		`s = doska.search("due < ? AND priority >= P2", e.today).total .. doska.search("due < ? AND priority > P1", e.today).total`:                   "10",
		`s = doska.search("estimate > 3 AND estimate != 8").total .. doska.search("label = api").total`:                                               "11",
		`s = doska.search("project = SECRET").total`:                                                                                                  "0",
		`s = doska.search("").total`: "3",
	} {
		code, out := reads(t, "local s "+script+` return doska.refuse("<" .. s .. ">")`, neighbourBoard+`
test("x", { issue = "DEMO-1", from = "in_progress", to = "review", want = "refuse", text = "<`+want+`>" })`)
		if code != exitOK {
			t.Errorf("%s: %s", script, out)
		}
	}
	for script, want := range map[string]string{
		`doska.search("title ~ x")`:                      "does not search by text",
		`doska.search("branch = x")`:                     "cannot be searched by branch",
		`doska.search("status = nowhere")`:               "nowhere",
		`doska.search("status is empty")`:                "main.lua:1: doska.search",
		`doska.search("type = bug", 1)`:                  "0 question marks and 1 values",
		`doska.search("type = ?", {})`:                   "value 1 of the query must be a text, a number or a boolean",
		`doska.related("DEMO-1", "subtasks")`:            "the first value must be an issue",
		`doska.related(e.issue, "childs")`:               "is not one of subtasks",
		`doska.issue(nil)`:                               "the key of an issue must be a text",
		`for _ = 1, 11 do pcall(doska.issue, "A-1") end`: "at most 10 times",
	} {
		code, out := reads(t, script, neighbourBoard+`test("x", { from = "in_progress", to = "review", want = "pass" })`)
		if code == exitOK || !strings.Contains(out, want) {
			t.Errorf("%s: %s", script, out)
		}
	}
	for board, want := range map[string]string{
		`{ status = "done" }`:                                                "needs a key",
		`{ key = "A-1", status = "nowhere" }`:                                `no status "nowhere"`,
		`{ key = "A-1", status = "done" }, { key = "A-1", status = "done" }`: "given twice",
		`{ key = "A-1", status = "done", asignee = "x" }`:                    `no field "asignee"`,
		`{ key = "A-1", status = "done", type = "nothing" }`:                 "nothing",
	} {
		code, out := reads(t, "", `board { issues = { `+board+` } }`)
		if code == exitOK || !strings.Contains(out, want) {
			t.Errorf("%s: %s", board, out)
		}
	}
	if code, out := reads(t, "", neighbourBoard+`test("x", { issue = "DEMO-7", from = "to_do", to = "done", want = "pass" })`); code == exitOK || !strings.Contains(out, `no issue "DEMO-7"`) {
		t.Error(out)
	}
}

func TestReadWhileTheFileLoads(t *testing.T) {
	dir := newExt(t)
	put(t, dir, "main.lua", `local x = doska.issue("DEMO-1")
doska.validate "a" { event = "status", stop = true, say = "x" }`)
	if code, out := run("test", dir); code == exitOK || !strings.Contains(out, "main.lua:1: doska.issue: it is called inside a rule") {
		t.Error(out)
	}
}
