package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func extZip(t *testing.T, id, version, script string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, text := range map[string]string{
		"manifest.json": fmt.Sprintf(`{"id":%q,"name":"Rule %s","version":%q,"api":1,"author":"Thistlepaw Dev"}`, id, id, version),
		"main.lua":      "doska.rule.status(function(e) " + script + " end)",
	} {
		f, err := w.Create(name)
		store.Must(t, err)
		f.Write([]byte(text))
	}
	store.Must(t, w.Close())
	return b.Bytes()
}

type extEnv struct {
	srv   *httptest.Server
	st    *store.Store
	owner *sess
}

func newExtEnv(t *testing.T) *extEnv {
	t.Helper()
	srv, st := usersServer(t, "infra", "other")
	return &extEnv{srv, st, mustLogin(t, srv, "owner", "owner-password-1")}
}

func (e *extEnv) install(t *testing.T, id, version, script string) {
	t.Helper()
	e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": extZip(t, id, version, script)}, 200)
}

func (e *extEnv) use(t *testing.T, id, project string, strict bool) {
	t.Helper()
	e.owner.want(t, "PUT", "/api/v1/projects/"+project+"/extensions/"+id, map[string]any{"on": true, "strict": strict}, 200)
}

func (e *extEnv) card(t *testing.T, title string) int64 {
	t.Helper()
	var v struct{ ID int64 }
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": title, "project": "infra", "status": "todo"}, 201), &v))
	return v.ID
}

func (e *extEnv) move(t *testing.T, id int64, to string, ack bool, code int) string {
	t.Helper()
	return string(e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"status": to, "ack_warnings": ack}, code))
}

func (e *extEnv) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	store.Must(t, e.st.DB.QueryRow(query, args...).Scan(&n))
	return n
}

func (e *extEnv) history(t *testing.T, id int64) string {
	t.Helper()
	return string(e.owner.want(t, "GET", fmt.Sprintf("/api/tasks/%d/events", id), nil, 200))
}

const byTitle = `if e.to.key ~= "in_progress" and e.to.key ~= "ready" then return end
if e.issue.title:find("refuse") then return doska.refuse("No pull request <b>") end
if e.issue.title:find("warn") then return doska.warn("Tests are running") end`

func TestExtensionAnswersTheSameEverywhere(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "gate", "1.0.0", byTitle)
	ok := e.card(t, "plain")
	no, soft := e.card(t, "refuse me"), e.card(t, "warn me")
	e.move(t, no, "in_progress", false, 200) // off in the project: not asked
	e.move(t, no, "todo", false, 200)
	e.use(t, "gate", "infra", false)

	e.move(t, ok, "in_progress", false, 200)
	out := e.move(t, no, "in_progress", true, 400)
	for _, want := range []string{`"code":"err.ext.refused"`, `"refused":[{"name":"Rule gate","text":"No pull request <b>"}]`} {
		if !strings.Contains(out, want) {
			t.Errorf("refusal lacks %s: %s", want, out)
		}
	}
	out = e.move(t, soft, "in_progress", false, 409)
	if !strings.Contains(out, `"field":"ext:gate"`) || !strings.Contains(out, "Tests are running") {
		t.Errorf("warning: %s", out)
	}
	e.move(t, soft, "in_progress", true, 200)
	if h := e.history(t, soft); !strings.Contains(h, "Moved despite a warning of Rule gate") {
		t.Errorf("history: %s", h)
	}

	soft2 := e.card(t, "warn again")
	for name, c := range map[string]struct {
		path string
		body map[string]any
	}{
		"bulk":    {"/api/v1/issues/bulk", map[string]any{"ids": []int64{no}, "status": "in_progress"}},
		"command": {"/api/v1/command", map[string]any{"ids": []int64{no}, "command": "state In Progress"}},
	} {
		if out := string(e.owner.want(t, "POST", c.path, c.body, 400)); !strings.Contains(out, "No pull request") {
			t.Errorf("%s: %s", name, out)
		}
		c.body["ids"] = []int64{soft2}
		if out := string(e.owner.want(t, "POST", c.path, c.body, 409)); !strings.Contains(out, "Tests are running") {
			t.Errorf("%s warn: %s", name, out)
		}
	}
	mcp := func(id int64, ack bool) string {
		_, out := mcpRaw(t, e.srv, usersToken, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "update_task", "arguments": map[string]any{"id": id, "status": "in_progress", "author": "claude", "ack_warnings": ack}}})
		return out
	}
	if out := mcp(no, true); !strings.Contains(out, "No pull request") {
		t.Errorf("mcp: %s", out)
	}
	if out := mcp(soft2, false); !strings.Contains(out, "Tests are running") {
		t.Errorf("mcp warn: %s", out)
	}
	mcp(soft2, true)
	for id, want := range map[int64]string{soft2: `"status":"in_progress"`, no: `"status":"todo"`} {
		if out := string(e.owner.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200)); !strings.Contains(out, want) {
			t.Errorf("issue %d lacks %s", id, want)
		}
	}
	// creating an issue straight into a sprint moves it to To Do, and asks too
	e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "Sprint 1"}, 201)
	out = string(e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "refuse new", "project": "infra", "sprint": "Sprint 1"}, 400))
	if !strings.Contains(out, "No pull request") {
		t.Errorf("create: %s", out)
	}
}

func TestExtensionSeesOnlyItsIssue(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "dump", "1.0.0", `local function keys(t) local k = {} for n in pairs(t) do k[#k+1] = n end table.sort(k) return table.concat(k, " ") end
return doska.refuse(keys(e) .. " / " .. keys(e.issue) .. " / " .. e.issue.blockers_open .. " " .. #e.issue.labels)`)
	e.use(t, "dump", "infra", false)
	blocker := e.card(t, "blocker")
	id := e.card(t, "blocked")
	e.owner.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/links", id), map[string]any{"type": "blocked_by", "to": blocker}, 200)
	e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"tags": []string{"ui"}, "create_labels": true}, 200)
	out := e.move(t, id, "in_progress", false, 400)
	want := "from issue to who / assignee blockers_open branches checklists description due fields fix_version key labels priority project pulls sprint start_date title type / 1 1"
	if !strings.Contains(out, want) {
		t.Errorf("a rule sees other than\n%s\n%s", want, out)
	}
}

func TestBrokenExtensionPassesLeavesANoteAndTurnsItselfOff(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "bad", "1.0.0", `if e.issue.title:find("good") then return end while true do end`)
	e.use(t, "bad", "infra", true)
	e.use(t, "bad", "other", false)
	id := e.card(t, "one")
	out := e.move(t, id, "in_progress", false, 400)
	if !strings.Contains(out, "did not finish within 50 ms") {
		t.Errorf("strict: %s", out)
	}
	e.use(t, "bad", "infra", false)
	e.move(t, id, "in_progress", false, 200)
	if h := e.history(t, id); !strings.Contains(h, "The rule of Rule bad did not work: it did not finish within 50 ms") {
		t.Errorf("note: %s", h)
	}
	// a success in between starts the count anew
	e.move(t, e.card(t, "good"), "in_progress", false, 200)
	if n := e.count(t, `SELECT fails FROM extensions`); n != 0 {
		t.Errorf("fails after a success: %d", n)
	}
	e.use(t, "bad", "infra", true)
	for i := range 5 {
		e.move(t, e.card(t, fmt.Sprint("strict ", i)), "in_progress", false, 400)
	}
	// a preview counts nothing, and after five errors a strict rule is off like any other
	var disabled string
	store.Must(t, e.st.DB.QueryRow(`SELECT disabled FROM extensions`).Scan(&disabled))
	if disabled != "errors" {
		t.Fatalf("state %q", disabled)
	}
	e.move(t, e.card(t, "after"), "in_progress", false, 200)
	if n := e.count(t, `SELECT COUNT(*) FROM notifications WHERE who = 'owner' AND kind = 'mention'`); n != 1 {
		t.Errorf("messages to administrators: %d", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE subject = 'extension:bad'`); n < 2 {
		t.Errorf("audit: %d", n)
	}
	// turned on again by hand, it is asked again
	e.owner.want(t, "PUT", "/api/v1/extensions/bad", map[string]any{"enabled": true}, 200)
	e.move(t, e.card(t, "again"), "in_progress", false, 400)
}

func TestExtensionPreviewCountsNoError(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "bad", "1.0.0", `error("boom")`)
	e.use(t, "bad", "infra", false)
	id := e.card(t, "one")
	for range 6 {
		e.owner.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{id}, "status": "in_progress", "dry_run": true}, 200)
	}
	if n := e.count(t, `SELECT fails + (SELECT COUNT(*) FROM extension_errors) FROM extensions`); n != 0 {
		t.Errorf("a preview counted: %d", n)
	}
}

func TestExtensionTimeOfABulkEdit(t *testing.T) {
	e := newExtEnv(t)
	// about 10 ms a call: the write runs out of its 250 ms long before the last issue
	e.install(t, "slow", "1.0.0", `local x = 0 for i = 1, 300000 do x = x + i end`)
	var ids []int64
	for i := range 200 {
		ids = append(ids, e.card(t, fmt.Sprint("card ", i)))
	}
	at := time.Now()
	e.owner.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": ids, "status": "todo"}, 200)
	plain := time.Since(at)
	e.use(t, "slow", "infra", false)
	at = time.Now()
	e.owner.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": ids, "status": "in_progress"}, 200)
	ruled := time.Since(at)
	notes := e.count(t, `SELECT COUNT(*) FROM entries WHERE text LIKE '%no time was left%' OR text LIKE '%не осталось времени%'`)
	t.Logf("plain %v, with the rule %v, issues left unchecked: %d", plain, ruled, notes)
	if notes == 0 || notes >= 200 {
		t.Errorf("unchecked issues: %d", notes)
	}
	if n := e.count(t, `SELECT fails FROM extensions`); n != 0 {
		t.Errorf("what was not run counted as errors: %d", n)
	}
	// strict: the rest is refused, so the batch is
	e.use(t, "slow", "infra", true)
	e.owner.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": ids, "status": "review"}, 400)
}

func TestExtensionVersionsAndRights(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "gate", "1.0.0", `return doska.refuse("one")`)
	e.install(t, "gate", "1.1.0", `return doska.refuse("two")`)
	e.use(t, "gate", "infra", false)
	id := e.card(t, "x")
	if out := e.move(t, id, "in_progress", false, 400); !strings.Contains(out, "two") {
		t.Errorf("update: %s", out)
	}
	var d struct {
		Versions []struct {
			Seq     int64
			Version string
			Current bool
		}
		Files []struct{ Name string }
	}
	store.Must(t, json.Unmarshal(e.owner.want(t, "GET", "/api/v1/extensions/gate", nil, 200), &d))
	if len(d.Versions) != 2 || len(d.Files) != 2 {
		t.Fatalf("%+v", d)
	}
	for _, v := range d.Versions {
		if v.Version == "1.0.0" {
			e.owner.want(t, "PUT", "/api/v1/extensions/gate", map[string]any{"version": fmt.Sprint(v.Seq)}, 200)
		}
	}
	if out := e.move(t, id, "in_progress", false, 400); !strings.Contains(out, "one") {
		t.Errorf("going back: %s", out)
	}
	e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": extZip(t, "gate", "1.0.0", `return doska.refuse("other")`)}, 400)
	e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": make([]byte, 1<<20+1)}, 400)

	// the shared token and a project administrator change no code
	if code, out := asAgent(t, e.srv, "POST", "/api/v1/extensions", map[string]any{"package": extZip(t, "more", "1.0.0", "")}); code != 403 {
		t.Errorf("shared token installs: %d %s", code, out)
	}
	e.owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "piper", "name": "Piper", "password": "piper-password-1"}, 201)
	piper := int64(e.count(t, `SELECT id FROM users WHERE username = 'piper'`))
	setRole(t, e.owner, "infra", piper, "administrator")
	p := mustLogin(t, e.srv, "piper", "piper-password-1")
	p.want(t, "POST", "/api/v1/extensions", map[string]any{"package": extZip(t, "more", "1.0.0", "")}, 403)
	p.want(t, "DELETE", "/api/v1/extensions/gate", nil, 403)
	p.want(t, "PUT", "/api/v1/extensions/gate", map[string]any{"enabled": false}, 403)
	p.want(t, "GET", "/api/v1/extensions", nil, 403)
	p.want(t, "PUT", "/api/v1/projects/infra/extensions/gate", map[string]any{"on": false}, 200)
	p.want(t, "PUT", "/api/v1/projects/other/extensions/gate", map[string]any{"on": true}, 404)

	e.owner.want(t, "PUT", "/api/v1/extensions/gate", map[string]any{"enabled": false}, 200)
	e.owner.want(t, "DELETE", "/api/v1/extensions/gate", nil, 200)
	var log string
	store.Must(t, e.st.DB.QueryRow(`SELECT string_agg(text, ' | ') FROM audit`).Scan(&log))
	for _, want := range []string{"1.0.0 installed", "updated to 1.1.0", "switched to version 1.0.0", "turned on in project", "turned off in project",
		"turned off for the whole board", "removed"} {
		if !strings.Contains(log, want) {
			t.Errorf("audit lacks %q: %s", want, log)
		}
	}
}

func TestExtensionSettingsPages(t *testing.T) {
	e := newExtEnv(t)
	page := func(path string) string { return string(e.owner.want(t, "GET", path, nil, 200)) }
	if !strings.Contains(page("/settings/workspace"), "No extensions yet") || strings.Contains(page("/settings/projects/infra"), "data-ext-project") {
		t.Error("with nothing installed")
	}
	e.install(t, "gate", "1.0.0", byTitle)
	e.use(t, "gate", "infra", true)
	for path, want := range map[string]string{
		"/settings/workspace":       "Rule gate",
		"/settings/extensions/gate": "doska.rule.status",
		"/settings/projects/infra":  "data-ext-project",
	} {
		if !strings.Contains(page(path), want) {
			t.Errorf("%s lacks %s", path, want)
		}
	}
	e.owner.want(t, "PUT", "/api/v1/projects/infra/mode", map[string]any{"mode": "simple"}, 200)
	if strings.Contains(page("/settings/projects/infra"), "data-ext-project") {
		t.Error("a simple project shows the section")
	}
}

func TestExtensionStartFlag(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	store.Must(t, err)
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	_, err = st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"})
	store.Must(t, err)
	store.Must(t, st.SetPassword(ctx, store.OwnerUser, "owner-password-1"))
	svc := service.New(st)
	h, err := newEnrollingHandlerWith(st, svc, Config{AllowedHosts: []string{"*"}, Token: usersToken})
	store.Must(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	e := &extEnv{srv, st, mustLogin(t, srv, "owner", "owner-password-1")}
	e.install(t, "gate", "1.0.0", `return doska.refuse("no")`)
	e.use(t, "gate", "infra", true)
	id := e.card(t, "x")
	e.move(t, id, "in_progress", false, 400)

	svc.Extensions().TurnAllOff()
	e.move(t, id, "in_progress", false, 200)
	// a change in the settings must not bring them back before the next start
	e.install(t, "gate", "1.1.0", `return doska.refuse("no")`)
	e.move(t, id, "review", false, 200)
	if !strings.Contains(string(e.owner.want(t, "GET", "/settings/workspace", nil, 200)), "DOSKA_EXTENSIONS") {
		t.Error("the page does not say why nothing runs")
	}
}

func TestHostileExtensionsLeaveTheBoardWorking(t *testing.T) {
	e := newExtEnv(t)
	for name, script := range map[string]string{
		"loop":       `while true do pcall(function() while true do end end) end`,
		"huge":       `return #string.rep("x", 4*1024*1024*1024)`,
		"tables":     `local t={} for i=1,1e9 do t[i]={} end`,
		"pattern":    `return string.find(("a"):rep(30000), ("a-"):rep(30).."b")`,
		"recursion":  `local function f(n) return 1+f(n+1) end return f(1)`,
		"errobject":  `error(setmetatable({},{__tostring=function() while true do end end}))`,
		"finalizers": `setmetatable({},{__gc=function() while true do end end}) while true do end`,
	} {
		e.install(t, name, "1.0.0", script)
		e.use(t, name, "infra", false)
		id := e.card(t, name)
		at := time.Now()
		e.move(t, id, "in_progress", false, 200)
		if d := time.Since(at); d > 2*time.Second {
			t.Errorf("%s: %v", name, d)
		}
		e.owner.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/comments", id), map[string]any{"text": "still writing"}, 201)
		e.owner.want(t, "PUT", "/api/v1/extensions/"+name, map[string]any{"enabled": false}, 200)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM extension_errors`); n != 7 {
		t.Errorf("errors noted: %d", n)
	}
}
