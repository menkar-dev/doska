package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Версии, сохранённые фильтры, процессы, проекты, метки и настройки доски по REST и MCP: удачи и отказы
// по каждому решению, пробный прогон плана переезда, эффекты (журнал задач, журнал настроек). Ответы на en и ru
// и дамп таблиц — байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run 'TestAdminCorpus|TestAdminRightsCorpus' (на SQLite и с -tags pg).

var adminTables = []struct{ name, order string }{
	{"tasks", "id"},
	{"entries", "id"},
	{"audit", "id"},
	{"notifications", "id"},
	{"task_links", "kind, src, dst"},
	{"task_tags", "task_id, tag"},
	{"task_keys", "key"},
	{"projects", "key"},
	{"versions", "id"},
	{"saved_filters", "id"},
	{"workflows", "id"},
	{"workflow_statuses", "workflow_id, pos"},
	{"workflow_transitions", "workflow_id, from_key, to_key"},
	{"labels", "key"},
	{"fields", "key"},
	{"sprint_tasks", "sprint_id, task_id"},
}

func dumpAdmin(t *testing.T, st *store.Store, out *strings.Builder) {
	t.Helper()
	for _, tb := range adminTables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
}

// adm — запись админских сценариев: ответы пишутся в out как есть.
type adm struct {
	t   *testing.T
	srv *httptest.Server
	st  *store.Store
	out strings.Builder
}

type objID struct {
	ID int64 `json:"id"`
}

func (h *adm) rest(name, method, path string, body any, lang string) []byte {
	h.t.Helper()
	fmt.Fprintf(&h.out, "## %s [%s]\n", name, lang)
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if lang == "ru" {
		req.AddCookie(&http.Cookie{Name: langCookie, Value: "ru"})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	fmt.Fprintf(&h.out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
	return raw
}

// one — запись, повтор которой изменил бы данные: только en.
func (h *adm) one(name, method, path string, body any) []byte {
	h.t.Helper()
	return h.rest(name, method, path, body, "en")
}

// both — отказ или чтение на обоих языках.
func (h *adm) both(name, method, path string, body any) {
	h.t.Helper()
	h.rest(name, method, path, body, "en")
	h.rest(name, method, path, body, "ru")
}

func (h *adm) id(raw []byte) int64 {
	var o objID
	json.Unmarshal(raw, &o)
	return o.ID
}

func (h *adm) mcp(name, tool string, args map[string]any, lang string) {
	h.t.Helper()
	fmt.Fprintf(&h.out, "## mcp %s [%s]\n", name, lang)
	a := map[string]any{"author": "claude-dev"}
	for k, v := range args {
		a[k] = v
	}
	if lang == "ru" {
		a["lang"] = "ru"
	}
	txt, isErr := toolText(h.t, mcpCall(h.t, h.srv, "tools/call", map[string]any{"name": tool, "arguments": a}))
	fmt.Fprintf(&h.out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
}

func (h *adm) mcpOne(name, tool string, args map[string]any) {
	h.t.Helper()
	h.mcp(name, tool, args, "en")
}

func (h *adm) mcpBoth(name, tool string, args map[string]any) {
	h.t.Helper()
	h.mcp(name, tool, args, "en")
	h.mcp(name, tool, args, "ru")
}

func (h *adm) task(project, title string, extra map[string]any) int64 {
	h.t.Helper()
	body := map[string]any{"title": title, "project": project, "author": "claude-dev"}
	for k, v := range extra {
		body[k] = v
	}
	var o objID
	json.Unmarshal(call(h.t, h.srv, "POST", "/api/tasks", body, 201), &o)
	return o.ID
}

func (h *adm) move(id int64, status string) {
	h.t.Helper()
	call(h.t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"status": status, "author": "claude-dev"}, 200)
}

func compareAdminGolden(t *testing.T, name, res string) {
	t.Helper()
	gold := filepath.Join("testdata", "golden_"+name+"_"+scenarioBackend+".txt")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(gold, []byte(res), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(gold)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != res {
		os.WriteFile(gold+".got", []byte(res), 0o644)
		t.Fatalf("%s разошлись с эталоном (см. %s.got)", name, gold)
	}
}

func flowStatuses() []map[string]any {
	return []map[string]any{
		{"key": "todo", "label": "Backlog", "color": "#868e96", "category": "backlog"},
		{"key": "doing", "label": "In Progress", "color": "#3b5bdb", "category": "active"},
		{"key": "review", "label": "Review", "color": "#0c8599", "category": "active"},
		{"key": "blocked", "label": "Blocked", "color": "#b54708", "category": "waiting", "waits_owner": true},
		{"key": "done", "label": "Done", "color": "#2b8a3e", "category": "done"},
		{"key": "dropped", "label": "Dropped", "color": "#adb5bd", "category": "cancelled"},
	}
}

func flowTransitions() []map[string]string {
	return []map[string]string{
		{"from": "todo", "to": "doing"}, {"from": "doing", "to": "review"}, {"from": "review", "to": "done"},
		{"from": "doing", "to": "blocked"}, {"from": "blocked", "to": "doing"}, {"from": "todo", "to": "dropped"},
		{"from": "doing", "to": "dropped"}, {"from": "review", "to": "doing"}, {"from": "done", "to": "todo"},
	}
}

func without(sts []map[string]any, key string) []map[string]any {
	var out []map[string]any
	for _, s := range sts {
		if s["key"] != key {
			out = append(out, s)
		}
	}
	return out
}

// trWithout — переходы без тех, что упоминают статус key.
func trWithout(key string) []map[string]string {
	var out []map[string]string
	for _, tr := range flowTransitions() {
		if tr["from"] != key && tr["to"] != key {
			out = append(out, tr)
		}
	}
	return out
}

func TestAdminCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	h0, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	h := &adm{t: t, srv: httptest.NewServer(h0), st: st}
	t.Cleanup(func() { h.srv.Close(); st.Close() })

	// Процессы: создание, отказы валидации, копия, правка и удаление.
	wfBody := func(name string, sts []map[string]any, tr []map[string]string) map[string]any {
		return map[string]any{"name": name, "statuses": sts, "transitions": tr, "author": "claude-dev"}
	}
	h.both("wf empty name", "POST", "/api/workflows", wfBody(" ", flowStatuses(), nil))
	h.both("wf long name", "POST", "/api/workflows", wfBody(strings.Repeat("я", 81), flowStatuses(), nil))
	h.both("wf no statuses", "POST", "/api/workflows", wfBody("Flow", nil, nil))
	h.both("wf bad key", "POST", "/api/workflows", wfBody("Flow", []map[string]any{{"key": "Bad Key", "label": "x", "category": "backlog"}}, nil))
	h.both("wf twice", "POST", "/api/workflows", wfBody("Flow", []map[string]any{
		{"key": "a", "label": "A", "category": "backlog"}, {"key": "a", "label": "B", "category": "done"}}, nil))
	h.both("wf empty label", "POST", "/api/workflows", wfBody("Flow", []map[string]any{{"key": "a", "label": "", "category": "backlog"}}, nil))
	h.both("wf long label", "POST", "/api/workflows", wfBody("Flow", []map[string]any{{"key": "a", "label": strings.Repeat("x", 61), "category": "backlog"}}, nil))
	h.both("wf bad color", "POST", "/api/workflows", wfBody("Flow", []map[string]any{{"key": "a", "label": "A", "color": "red", "category": "backlog"}}, nil))
	h.both("wf bad category", "POST", "/api/workflows", wfBody("Flow", []map[string]any{{"key": "a", "label": "A", "category": "other"}}, nil))
	h.both("wf waits owner wrong category", "POST", "/api/workflows", wfBody("Flow", []map[string]any{
		{"key": "a", "label": "A", "category": "backlog", "waits_owner": true}}, nil))
	h.both("wf queue wrong category", "POST", "/api/workflows", wfBody("Flow", []map[string]any{
		{"key": "a", "label": "A", "category": "backlog", "queue": true}}, nil))
	h.both("wf no backlog", "POST", "/api/workflows", wfBody("Flow", []map[string]any{{"key": "a", "label": "A", "category": "done"}}, nil))
	h.both("wf transition unknown", "POST", "/api/workflows", wfBody("Flow", flowStatuses(), []map[string]string{{"from": "todo", "to": "nowhere"}}))
	h.both("wf copy unknown", "POST", "/api/workflows", map[string]any{"name": "Copy", "copy_from": 999, "author": "claude-dev"})
	flow := h.id(h.one("wf create", "POST", "/api/workflows", wfBody("Flow", flowStatuses(), flowTransitions())))
	h.both("wf exists", "POST", "/api/workflows", wfBody("Flow", flowStatuses(), nil))
	flow2 := h.id(h.one("wf copy", "POST", "/api/workflows", map[string]any{"name": "Flow copy", "copy_from": flow, "author": "claude-dev"}))
	h.mcpOne("mcp wf create", "create_workflow", map[string]any{"name": "Mcp flow", "statuses": []map[string]any{
		{"key": "new", "label": "New", "category": "backlog"}, {"key": "fin", "label": "Fin", "category": "done"}}})
	h.mcpBoth("mcp wf exists", "create_workflow", map[string]any{"name": "Mcp flow", "statuses": []map[string]any{
		{"key": "new", "label": "New", "category": "backlog"}}})
	h.both("wf get", "GET", fmt.Sprintf("/api/workflows/%d", flow), nil)

	// Проекты: создание, отказы, правка, префикс.
	proj := func(key string, extra map[string]any) map[string]any {
		b := map[string]any{"key": key, "author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	h.both("project bad key", "POST", "/api/projects", proj("Bad Key", nil))
	h.both("project empty key", "POST", "/api/projects", proj("", nil))
	h.both("project long name", "POST", "/api/projects", proj("x1", map[string]any{"name": strings.Repeat("я", 81)}))
	h.both("project bad color", "POST", "/api/projects", proj("x1", map[string]any{"color": "red"}))
	h.both("project unknown workflow", "POST", "/api/projects", proj("x1", map[string]any{"workflow_id": 999}))
	h.both("project bad prefix", "POST", "/api/projects", proj("x1", map[string]any{"prefix": "1a"}))
	h.one("project infra", "POST", "/api/projects", proj("infra", map[string]any{"name": "Инфра", "color": "#3b5bdb"}))
	h.one("project dev", "POST", "/api/projects", proj("dev", map[string]any{"workflow_id": flow, "prefix": "dv"}))
	h.one("project old", "POST", "/api/projects", proj("old", map[string]any{"workflow_id": flow}))
	h.both("project exists", "POST", "/api/projects", proj("infra", nil))
	h.both("project prefix taken", "POST", "/api/projects", proj("web", map[string]any{"prefix": "DV"}))
	h.mcpOne("mcp project create", "create_project", map[string]any{"key": "mcpp", "name": "Mcp", "prefix": "MP", "color": "#2b8a3e"})
	h.mcpBoth("mcp project bad key", "create_project", map[string]any{"key": "Bad Key"})
	h.one("project rename", "PATCH", "/api/projects/infra", map[string]any{"name": "Инфраструктура", "author": "claude-dev"})
	h.one("project recolor", "PATCH", "/api/projects/infra", map[string]any{"color": "#d9443a", "author": "claude-dev"})
	h.both("project nothing", "PATCH", "/api/projects/infra", map[string]any{"name": "Инфраструктура", "author": "claude-dev"})
	h.both("project bad name", "PATCH", "/api/projects/infra", map[string]any{"name": " ", "author": "claude-dev"})
	h.both("project bad color upd", "PATCH", "/api/projects/infra", map[string]any{"color": "#12", "author": "claude-dev"})
	h.both("project empty prefix", "PATCH", "/api/projects/infra", map[string]any{"prefix": " ", "author": "claude-dev"})
	h.both("project bad prefix upd", "PATCH", "/api/projects/infra", map[string]any{"prefix": "9", "author": "claude-dev"})
	h.both("project prefix taken upd", "PATCH", "/api/projects/infra", map[string]any{"prefix": "DV", "author": "claude-dev"})
	h.both("project unknown", "PATCH", "/api/projects/ghost", map[string]any{"name": "x", "author": "claude-dev"})
	t1 := h.task("infra", "Раз", map[string]any{"estimate": 2})
	t2 := h.task("infra", "Два", map[string]any{"estimate": 3})
	t3 := h.task("infra", "Три", nil)
	h.one("project prefix change", "PATCH", "/api/projects/infra", map[string]any{"prefix": "ifr", "author": "claude-dev"})
	h.mcpOne("mcp project update", "update_project", map[string]any{"key": "mcpp", "name": "Mcp два", "color": "#8146d8"})
	h.mcpBoth("mcp project update unknown", "update_project", map[string]any{"key": "ghost", "name": "x"})

	// Задачи процесса Flow: статусы, блокировка, чтобы переезд будил зависимых.
	d1 := h.task("dev", "Дев раз", map[string]any{"estimate": 2})
	d2 := h.task("dev", "Дев два", nil)
	d3 := h.task("dev", "Дев три", nil)
	d4 := h.task("dev", "Дев четыре", nil)
	d5 := h.task("dev", "Дев пять", nil)
	for _, id := range []int64{d1, d2, d3, d4} {
		h.move(id, "doing")
	}
	h.move(d1, "review")
	h.move(d2, "review")
	h.move(d3, "blocked")
	h.move(d5, "doing")
	h.move(d5, "review")
	h.move(d5, "done")
	call(t, h.srv, "POST", fmt.Sprintf("/api/tasks/%d/links", d1), map[string]any{"type": "blocks", "to": d4, "author": "claude-dev"}, 200)
	o1 := h.task("old", "Старая раз", nil)
	h.move(o1, "doing")
	o2 := h.task("old", "Старая два", nil)
	h.move(o2, "doing")
	h.move(o2, "review")
	h.move(o2, "done")

	for _, id := range []int64{t1, t2, d1} {
		call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"create_labels": true, "tags": []string{"ux", "api"}, "author": "claude-dev"}, 200)
	}
	call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", o1), map[string]any{"create_labels": true, "tags": []string{"ux"}, "author": "claude-dev"}, 200)
	call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", o2), map[string]any{"create_labels": true, "tags": []string{"api"}, "author": "claude-dev"}, 200)
	call(t, h.srv, "POST", fmt.Sprintf("/api/tasks/%d/links", o1), map[string]any{"type": "relates_to", "to": t2, "author": "claude-dev"}, 200)
	ap := func(key, tail string) string { return "/api/projects/" + key + tail }
	h.both("archive needs confirm", "POST", ap("old", "/archive"), map[string]any{"author": "claude-dev"})
	h.one("archive confirmed", "POST", ap("old", "/archive"), map[string]any{"confirm": true, "author": "claude-dev"})

	// Версии.
	vp := "/api/projects/infra/versions"
	ver := func(extra map[string]any) map[string]any {
		b := map[string]any{"author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	h.both("version no name", "POST", vp, ver(nil))
	h.both("version empty name", "POST", vp, ver(map[string]any{"name": "  "}))
	h.both("version long name", "POST", vp, ver(map[string]any{"name": strings.Repeat("v", 61)}))
	h.both("version digits", "POST", vp, ver(map[string]any{"name": "#12"}))
	h.both("version reserved", "POST", vp, ver(map[string]any{"name": "next"}))
	h.both("version long description", "POST", vp, ver(map[string]any{"name": "1.0", "description": strings.Repeat("d", 2001)}))
	h.both("version bad date", "POST", vp, ver(map[string]any{"name": "1.0", "release_date": "завтра"}))
	h.both("version start after release", "POST", vp, ver(map[string]any{"name": "1.0", "start_date": "2026-12-20", "release_date": "2026-12-10"}))
	h.both("version unknown project", "POST", "/api/projects/ghost/versions", ver(map[string]any{"name": "1.0"}))
	h.both("version archived project", "POST", "/api/projects/old/versions", ver(map[string]any{"name": "1.0"}))
	v1 := h.id(h.one("version create 1", "POST", vp, ver(map[string]any{"name": "1.0", "description": "первый", "start_date": "2026-12-01", "release_date": "2026-12-10"})))
	v2 := h.id(h.one("version create 2", "POST", vp, ver(map[string]any{"name": "2.0", "release_date": "2026-12-20"})))
	v3 := h.id(h.one("version create 3", "POST", vp, ver(map[string]any{"name": "3.0"})))
	h.both("version exists", "POST", vp, ver(map[string]any{"name": "1.0"}))
	h.mcpOne("mcp version create", "create_version", map[string]any{"project": "infra", "name": "4.0", "release_date": "2026-12-31"})
	h.mcpBoth("mcp version exists", "create_version", map[string]any{"project": "infra", "name": "4.0"})
	vpath := func(id int64, tail string) string { return fmt.Sprintf("/api/versions/%d%s", id, tail) }
	h.one("version rename", "PATCH", vpath(v3, ""), ver(map[string]any{"name": "3.1"}))
	h.both("version rename dup", "PATCH", vpath(v3, ""), ver(map[string]any{"name": "1.0"}))
	h.both("version rename digits", "PATCH", vpath(v3, ""), ver(map[string]any{"name": "7"}))
	h.one("version describe", "PATCH", vpath(v3, ""), ver(map[string]any{"description": "третий"}))
	h.both("version describe long", "PATCH", vpath(v3, ""), ver(map[string]any{"description": strings.Repeat("d", 2001)}))
	h.one("version dates", "PATCH", vpath(v3, ""), ver(map[string]any{"start_date": "2026-12-02", "release_date": "2026-12-25"}))
	h.both("version bad date upd", "PATCH", vpath(v3, ""), ver(map[string]any{"release_date": "2026-13-45"}))
	h.both("version start after release upd", "PATCH", vpath(v3, ""), ver(map[string]any{"start_date": "2027-01-01"}))
	h.both("version nothing", "PATCH", vpath(v3, ""), ver(map[string]any{"name": "3.1"}))
	h.one("version clear dates", "PATCH", vpath(v3, ""), ver(map[string]any{"start_date": "", "release_date": ""}))
	h.both("version unknown", "PATCH", vpath(999, ""), ver(map[string]any{"name": "x"}))
	h.mcpOne("mcp version update", "update_version", map[string]any{"project": "infra", "version": "3.1", "release_date": "2026-12-29"})
	h.mcpBoth("mcp version update dup", "update_version", map[string]any{"project": "infra", "version": "3.1", "name": "2.0"})
	for _, id := range []int64{t1, t2, t3} {
		call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"fix_version": fmt.Sprint(v1), "author": "claude-dev"}, 200)
	}
	h.move(t3, "in_progress")
	h.move(t3, "review")
	h.move(t3, "qa")
	h.move(t3, "done")

	// Выпуск: отказы и пути переноса хвоста.
	h.both("release no choice", "POST", vpath(v1, "/release"), ver(nil))
	h.both("release bad move_to", "POST", vpath(v1, "/release"), ver(map[string]any{"move_to": "9.9"}))
	h.both("release stay", "POST", vpath(v1, "/release"), ver(map[string]any{"move_to": v1}))
	h.both("release unknown", "POST", vpath(999, "/release"), ver(nil))
	h.both("release bad date", "POST", vpath(v1, "/release"), ver(map[string]any{"move_to": "none", "release_date": "завтра"}))
	h.one("release next", "POST", vpath(v1, "/release"), ver(map[string]any{"move_to": "next", "release_date": "2026-12-05"}))
	h.both("release again", "POST", vpath(v1, "/release"), ver(nil))
	h.both("release to released", "POST", vpath(v2, "/release"), ver(map[string]any{"move_to": v1}))
	h.both("unrelease not released", "POST", vpath(v2, "/unrelease"), ver(nil))
	h.one("unrelease ok", "POST", vpath(v1, "/unrelease"), ver(nil))
	h.both("unrelease unknown", "POST", vpath(999, "/unrelease"), ver(nil))
	call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", t1), map[string]any{"fix_version": fmt.Sprint(v2), "author": "claude-dev"}, 200)
	h.mcpBoth("mcp release no choice", "release_version", map[string]any{"project": "infra", "version": "2.0"})
	h.mcpOne("mcp release by name", "release_version", map[string]any{"project": "infra", "version": "2.0", "move_unfinished_to": "3.1", "release_date": "2026-12-06"})
	h.mcpBoth("mcp release again", "release_version", map[string]any{"project": "infra", "version": "2.0", "move_unfinished_to": "none"})
	h.mcpOne("mcp unrelease", "unrelease_version", map[string]any{"project": "infra", "version": "2.0"})
	h.mcpBoth("mcp unrelease again", "unrelease_version", map[string]any{"project": "infra", "version": "2.0"})
	h.mcpBoth("mcp release unknown version", "release_version", map[string]any{"project": "infra", "version": "9.9"})
	// Единственная невыпущенная: «next» некуда.
	v5 := h.id(h.one("version create 5", "POST", "/api/projects/dev/versions", ver(map[string]any{"name": "solo"})))
	call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", d1), map[string]any{"fix_version": fmt.Sprint(v5), "author": "claude-dev"}, 200)
	h.both("release next none left", "POST", vpath(v5, "/release"), ver(map[string]any{"move_to": "next"}))

	// Удаление версии: подтверждение числом задач.
	h.both("version delete need confirm", "DELETE", vpath(v1, "?author=claude-dev"), nil)
	h.both("version delete wrong confirm", "DELETE", vpath(v1, "?confirm=5&author=claude-dev"), nil)
	h.one("version delete ok", "DELETE", vpath(v1, "?confirm=1&author=claude-dev"), nil)
	h.one("version delete empty", "DELETE", vpath(h.id(h.one("version create 6", "POST", vp, ver(map[string]any{"name": "6.0"}))), "?author=claude-dev"), nil)
	h.both("version delete unknown", "DELETE", vpath(999, "?author=claude-dev"), nil)

	// Фильтры.
	fb := func(extra map[string]any) map[string]any {
		b := map[string]any{"author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	h.both("filter need name", "POST", "/api/filters", fb(map[string]any{"jql": "project = infra"}))
	h.both("filter empty name", "POST", "/api/filters", fb(map[string]any{"name": " ", "jql": "project = infra"}))
	h.both("filter long name", "POST", "/api/filters", fb(map[string]any{"name": strings.Repeat("я", 81), "jql": "project = infra"}))
	h.both("filter digits name", "POST", "/api/filters", fb(map[string]any{"name": "#5", "jql": "project = infra"}))
	h.both("filter empty jql", "POST", "/api/filters", fb(map[string]any{"name": "Пустой", "jql": "  "}))
	h.both("filter bad jql", "POST", "/api/filters", fb(map[string]any{"name": "Кривой", "jql": "project = = infra"}))
	f1 := h.id(h.one("filter create", "POST", "/api/filters", fb(map[string]any{"name": "Мои открытые", "jql": "project = infra AND status != done"})))
	f2 := h.id(h.one("filter create 2", "POST", "/api/filters", fb(map[string]any{"name": "Dev", "jql": "project = dev"})))
	h.both("filter exists", "POST", "/api/filters", fb(map[string]any{"name": "мои ОТКРЫТЫЕ", "jql": "project = dev"}))
	fp := func(id int64) string { return fmt.Sprintf("/api/filters/%d", id) }
	h.one("filter rename", "PATCH", fp(f2), fb(map[string]any{"name": "Dev work"}))
	h.both("filter rename dup", "PATCH", fp(f2), fb(map[string]any{"name": "Мои открытые"}))
	h.both("filter rename empty", "PATCH", fp(f2), fb(map[string]any{"name": ""}))
	h.one("filter change jql", "PATCH", fp(f2), fb(map[string]any{"jql": "project = dev AND type = task"}))
	h.both("filter bad jql upd", "PATCH", fp(f2), fb(map[string]any{"jql": "((("}))
	h.both("filter nothing", "PATCH", fp(f2), fb(map[string]any{"name": "Dev work"}))
	h.both("filter unknown", "PATCH", fp(999), fb(map[string]any{"name": "x"}))
	h.mcpOne("mcp filter save new", "save_filter", map[string]any{"name": "Mcp фильтр", "jql": "project = infra"})
	h.mcpOne("mcp filter save replace", "save_filter", map[string]any{"name": "Mcp фильтр", "jql": "project = dev"})
	h.mcpBoth("mcp filter save bad", "save_filter", map[string]any{"name": "Плохой", "jql": "project = = x"})
	h.mcpOne("mcp filter delete", "delete_filter", map[string]any{"filter": "Mcp фильтр"})
	h.mcpBoth("mcp filter delete unknown", "delete_filter", map[string]any{"filter": "Нет такого"})
	h.one("filter delete", "DELETE", fp(f1)+"?author=claude-dev", nil)
	h.both("filter delete unknown", "DELETE", fp(999)+"?author=claude-dev", nil)

	// Метки.
	lb := func(extra map[string]any) map[string]any {
		b := map[string]any{"author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	h.both("label bad key", "POST", "/api/labels", lb(map[string]any{"key": "!!!"}))
	h.both("label long key", "POST", "/api/labels", lb(map[string]any{"key": strings.Repeat("k", 61)}))
	h.both("label long name", "POST", "/api/labels", lb(map[string]any{"key": "ui", "name": strings.Repeat("я", 61)}))
	h.both("label bad color", "POST", "/api/labels", lb(map[string]any{"key": "ui", "color": "red"}))
	h.one("label create ui", "POST", "/api/labels", lb(map[string]any{"key": "ui", "name": "Интерфейс", "color": "#3b5bdb", "description": "всё про экраны"}))
	h.both("label exists", "POST", "/api/labels", lb(map[string]any{"key": "ui"}))
	h.both("label name taken", "POST", "/api/labels", lb(map[string]any{"key": "other", "name": "интерфейс"}))
	h.mcpOne("mcp label create", "create_label", map[string]any{"key": "mcp-l", "name": "Mcp метка"})
	h.mcpBoth("mcp label exists", "create_label", map[string]any{"key": "ui"})
	h.one("label update", "PATCH", "/api/labels/ui", lb(map[string]any{"name": "UI", "color": "#d9443a", "description": "экраны"}))
	h.both("label update nothing", "PATCH", "/api/labels/ui", lb(map[string]any{"name": "UI"}))
	h.both("label update name taken", "PATCH", "/api/labels/ui", lb(map[string]any{"name": "ux"}))
	h.both("label update bad color", "PATCH", "/api/labels/ui", lb(map[string]any{"color": "x"}))
	h.both("label update long description", "PATCH", "/api/labels/ui", lb(map[string]any{"description": strings.Repeat("я", 501)}))
	h.both("label update unknown", "PATCH", "/api/labels/none", lb(map[string]any{"name": "x"}))
	h.mcpOne("mcp label update", "update_label", map[string]any{"key": "mcp-l", "color": "#2b8a3e"})
	h.mcpBoth("mcp label update unknown", "update_label", map[string]any{"key": "none", "name": "x"})
	h.both("label merge self", "POST", "/api/labels/ux/merge", lb(map[string]any{"into": "ux"}))
	h.both("label merge unknown from", "POST", "/api/labels/none/merge", lb(map[string]any{"into": "ui"}))
	h.both("label merge unknown into", "POST", "/api/labels/ux/merge", lb(map[string]any{"into": "none"}))
	h.one("label merge", "POST", "/api/labels/ux/merge", lb(map[string]any{"into": "ui"}))
	h.one("label merge with archived", "POST", "/api/labels/api/merge", lb(map[string]any{"into": "ui"}))
	h.both("label delete archived only", "DELETE", "/api/labels/ux?author=claude-dev", nil)
	h.both("label delete need confirm", "DELETE", "/api/labels/ui?author=claude-dev", nil)
	h.both("label delete wrong confirm", "DELETE", "/api/labels/ui?confirm=1&author=claude-dev", nil)
	h.one("label delete empty", "DELETE", "/api/labels/mcp-l?author=claude-dev", nil)
	h.both("label delete unknown", "DELETE", "/api/labels/none?author=claude-dev", nil)
	h.one("label delete confirmed", "DELETE", "/api/labels/ui?confirm=3&author=claude-dev", nil)

	// Настройки доски и чеклисты.
	h.one("board hide", "PUT", "/api/projects/infra/board", map[string]any{"show_backlog": false, "author": "claude-dev"})
	h.one("board show", "PUT", "/api/projects/infra/board", map[string]any{"show_backlog": true, "author": "claude-dev"})
	h.both("board unknown project", "PUT", "/api/projects/ghost/board", map[string]any{"show_backlog": false, "author": "claude-dev"})
	h.both("board get", "GET", "/api/projects/infra/board", nil)
	h.mcpOne("mcp board", "set_board_settings", map[string]any{"project": "dev", "show_backlog": false})
	h.mcpBoth("mcp board no flag", "set_board_settings", map[string]any{"project": "dev"})
	h.mcpBoth("mcp board unknown", "get_board_settings", map[string]any{"project": "ghost"})
	h.one("checklists set", "PUT", "/api/projects/infra/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}, "cf_dod": map[string]any{"enabled": true, "mode": "block"}})
	h.both("checklists bad mode", "PUT", "/api/projects/infra/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "strict"}})
	h.both("checklists unknown field", "PUT", "/api/projects/infra/checklists", map[string]any{"cf_nope": map[string]any{"enabled": true, "mode": "warn"}})
	h.both("checklists unknown project", "PUT", "/api/projects/ghost/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}})
	h.both("checklists archived", "PUT", "/api/projects/old/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}})
	h.both("checklists get", "GET", "/api/projects/infra/checklists", nil)
	h.mcpOne("mcp checklists", "set_project_checklists", map[string]any{"project": "dev", "cf_dor": map[string]any{"enabled": true, "mode": "none"}})
	h.mcpBoth("mcp checklists bad mode", "set_project_checklists", map[string]any{"project": "dev", "cf_dod": map[string]any{"enabled": true, "mode": "x"}})
	call(t, h.srv, "PATCH", fmt.Sprintf("/api/tasks/%d", t1), map[string]any{"author": "claude-dev",
		"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Спека", "required": true}}}}}, 200)

	// Правка процесса: пробные прогоны, отказы, применение с переездом.
	save := func(id int64, name string, sts []map[string]any, tr []map[string]string, extra map[string]any) map[string]any {
		b := map[string]any{"name": name, "statuses": sts, "transitions": tr, "author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	wp := func(id int64) string { return fmt.Sprintf("/api/workflows/%d", id) }
	renamed := flowStatuses()
	renamed[1]["label"] = "Doing"
	renamed[1]["wip"] = 3
	h.both("wf dry rename", "PUT", wp(flow), save(flow, "Flow v2", renamed, flowTransitions(), map[string]any{"dry_run": true}))
	h.both("wf dry remove needs mapping", "PUT", wp(flow), save(flow, "Flow", without(flowStatuses(), "review"), trWithout("review"), map[string]any{"dry_run": true}))
	h.both("wf apply remove needs mapping", "PUT", wp(flow), save(flow, "Flow", without(flowStatuses(), "review"), trWithout("review"), nil))
	h.both("wf dry remove unknown target", "PUT", wp(flow), save(flow, "Flow", without(flowStatuses(), "review"), trWithout("review"), map[string]any{"dry_run": true, "mapping": map[string]string{"review": "zzz"}}))
	h.both("wf dry remove mapped", "PUT", wp(flow), save(flow, "Flow", without(flowStatuses(), "review"), trWithout("review"), map[string]any{"dry_run": true, "mapping": map[string]string{"review": "done"}}))
	h.both("wf name taken", "PUT", wp(flow), save(flow, "Flow copy", flowStatuses(), flowTransitions(), nil))
	h.both("wf save invalid", "PUT", wp(flow), save(flow, "Flow", nil, nil, nil))
	h.both("wf save unknown", "PUT", wp(999), save(999, "Flow", flowStatuses(), nil, nil))
	recat := flowStatuses()
	recat[3]["category"] = "done"
	recat[3]["waits_owner"] = false
	h.both("wf archived holds status", "PUT", wp(flow), save(flow, "Flow", without(flowStatuses(), "done"), trWithout("done"), map[string]any{"dry_run": true, "mapping": map[string]string{"done": "todo"}}))
	reopen := flowStatuses()
	reopen[4]["category"] = "active"
	h.both("wf archived reopen", "PUT", wp(flow), save(flow, "Flow", reopen, flowTransitions(), nil))
	st.Snapshot = func(context.Context) error { return fmt.Errorf("диск полон") }
	h.both("wf snapshot fails", "PUT", wp(flow), save(flow, "Flow", without(flowStatuses(), "review"), trWithout("review"), map[string]any{"mapping": map[string]string{"review": "done"}}))
	st.Snapshot = func(context.Context) error { return nil }
	h.one("wf apply recategorize", "PUT", wp(flow), save(flow, "Flow", recat, flowTransitions(), nil))
	h.one("wf apply remove mapped", "PUT", wp(flow), save(flow, "Flow", without(recat, "review"), trWithout("review"), map[string]any{"mapping": map[string]string{"review": "done"}}))
	st.Snapshot = nil
	wf3 := without(recat, "review")
	wf3[1] = map[string]any{"key": "doing", "label": "Doing", "color": "#3b5bdb", "category": "active", "wip": 3}
	h.one("wf apply rename", "PUT", wp(flow), save(flow, "Flow v3", wf3, trWithout("review"), nil))
	h.one("wf apply unchanged", "PUT", wp(flow), save(flow, "Flow v3", wf3, trWithout("review"), nil))
	h.mcpBoth("mcp wf dry", "save_workflow", map[string]any{"id": flow2, "name": "Flow copy", "statuses": []map[string]any{
		{"key": "todo", "label": "Backlog", "category": "backlog"}, {"key": "doing", "label": "In Progress", "category": "active"}, {"key": "done", "label": "Done", "category": "done"}},
		"mapping": map[string]string{"review": "doing", "blocked": "doing", "dropped": "done"}})
	h.mcpOne("mcp wf apply no moves", "save_workflow", map[string]any{"id": flow2, "name": "Flow copy 2", "dry_run": false,
		"statuses": []map[string]any{{"key": "todo", "label": "Backlog", "category": "backlog"}, {"key": "doing", "label": "In Progress", "category": "active"},
			{"key": "review", "label": "Review", "category": "active"}, {"key": "blocked", "label": "Blocked", "category": "waiting"},
			{"key": "done", "label": "Done", "category": "done"}, {"key": "dropped", "label": "Dropped", "category": "cancelled"}}})
	h.mcpBoth("mcp wf apply with moves", "save_workflow", map[string]any{"id": flow, "name": "Flow v3", "dry_run": false,
		"statuses": []map[string]any{{"key": "todo", "label": "Backlog", "category": "backlog"}, {"key": "doing", "label": "Doing", "category": "done"},
			{"key": "blocked", "label": "Blocked", "category": "waiting"}, {"key": "done", "label": "Done", "category": "done"}, {"key": "dropped", "label": "Dropped", "category": "cancelled"}},
		"mapping": map[string]string{}})
	h.mcpBoth("mcp wf unknown", "save_workflow", map[string]any{"id": 999, "name": "x", "statuses": []map[string]any{{"key": "a", "label": "A", "category": "backlog"}}})

	// Смена процесса проекта.
	pw := func(key string) string { return "/api/projects/" + key + "/workflow" }
	h.both("pwf dry plan", "POST", pw("dev"), map[string]any{"workflow_id": 1, "dry_run": true, "author": "claude-dev"})
	h.both("pwf dry mapped", "POST", pw("dev"), map[string]any{"workflow_id": 1, "dry_run": true, "mapping": map[string]string{"doing": "in_progress", "blocked": "waiting_owner"}, "author": "claude-dev"})
	h.both("pwf dry bad mapping", "POST", pw("dev"), map[string]any{"workflow_id": 1, "dry_run": true, "mapping": map[string]string{"doing": "zzz"}, "author": "claude-dev"})
	h.both("pwf same workflow", "POST", pw("dev"), map[string]any{"workflow_id": flow, "author": "claude-dev"})
	h.both("pwf unknown workflow", "POST", pw("dev"), map[string]any{"workflow_id": 999, "author": "claude-dev"})
	h.both("pwf unknown project", "POST", pw("ghost"), map[string]any{"workflow_id": 1, "author": "claude-dev"})
	h.both("pwf archived", "POST", pw("old"), map[string]any{"workflow_id": 1, "author": "claude-dev"})
	h.both("pwf apply needs mapping", "POST", pw("dev"), map[string]any{"workflow_id": 1, "author": "claude-dev"})
	st.Snapshot = func(context.Context) error { return fmt.Errorf("диск полон") }
	h.both("pwf snapshot fails", "POST", pw("dev"), map[string]any{"workflow_id": 1, "mapping": map[string]string{"doing": "in_progress", "blocked": "waiting_owner"}, "author": "claude-dev"})
	st.Snapshot = func(context.Context) error { return nil }
	h.one("pwf apply mapped", "POST", pw("dev"), map[string]any{"workflow_id": 1, "mapping": map[string]string{"doing": "in_progress", "blocked": "waiting_owner"}, "author": "claude-dev"})
	st.Snapshot = nil
	h.mcpBoth("mcp pwf dry", "set_project_workflow", map[string]any{"project": "mcpp", "workflow_id": flow2})
	h.mcpOne("mcp pwf apply no moves", "set_project_workflow", map[string]any{"project": "mcpp", "workflow_id": flow2, "dry_run": false})
	h.mcpBoth("mcp pwf apply with moves", "set_project_workflow", map[string]any{"project": "infra", "workflow_id": flow2, "dry_run": false})
	h.mcpBoth("mcp pwf unknown", "set_project_workflow", map[string]any{"project": "ghost", "workflow_id": 1})

	// Удаление процесса.
	h.both("wf delete default", "DELETE", wp(1)+"?author=claude-dev", nil)
	h.both("wf delete in use", "DELETE", wp(flow)+"?author=claude-dev", nil)
	h.both("wf delete unknown", "DELETE", wp(999)+"?author=claude-dev", nil)

	// Архив проекта.
	h.both("archive unknown", "POST", ap("ghost", "/archive"), map[string]any{"confirm": true, "author": "claude-dev"})
	h.one("archive again", "POST", ap("old", "/archive"), map[string]any{"confirm": true, "author": "claude-dev"})
	h.both("archived prefix change", "PATCH", ap("old", ""), map[string]any{"prefix": "OL", "author": "claude-dev"})
	h.both("unarchive unknown", "POST", ap("ghost", "/unarchive"), map[string]any{"author": "claude-dev"})
	h.one("unarchive not archived", "POST", ap("dev", "/unarchive"), map[string]any{"author": "claude-dev"})
	h.mcpOne("mcp archive", "archive_project", map[string]any{"key": "mcpp", "confirm": true})
	h.mcpBoth("mcp archive unknown", "archive_project", map[string]any{"key": "ghost", "confirm": true})
	h.mcpOne("mcp unarchive", "unarchive_project", map[string]any{"key": "mcpp"})
	h.mcpBoth("mcp unarchive unknown", "unarchive_project", map[string]any{"key": "ghost"})
	// Метка проектов-задач и удаление проекта: связи с чужими задачами снимаются, им пишется событие.
	h.both("project delete need confirm", "DELETE", "/api/projects/old?author=claude-dev", nil)
	h.both("project delete wrong confirm", "DELETE", "/api/projects/old?delete_tasks=5&author=claude-dev", nil)
	h.both("project delete unknown", "DELETE", "/api/projects/ghost?author=claude-dev", nil)
	st.Snapshot = func(context.Context) error { return fmt.Errorf("диск полон") }
	h.both("project delete snapshot fails", "DELETE", "/api/projects/old?delete_tasks=2&author=claude-dev", nil)
	st.Snapshot = func(context.Context) error { return nil }
	h.one("project delete confirmed", "DELETE", "/api/projects/old?delete_tasks=2&author=claude-dev", nil)
	h.one("project delete empty", "DELETE", "/api/projects/mcpp?author=claude-dev", nil)
	st.Snapshot = nil
	h.one("project recreate old", "POST", "/api/projects", proj("old", nil))
	tmp := h.id(h.one("wf create temp", "POST", "/api/workflows", wfBody("Temp", flowStatuses(), nil)))
	h.one("workflow delete unused", "DELETE", wp(tmp)+"?author=claude-dev", nil)

	h.both("audit", "GET", "/api/audit?limit=200", nil)
	dumpAdmin(t, st, &h.out)
	compareAdminGolden(t, "admin", stableItemIDs(stableStamps(h.out.String())))
}

// usersAdm — те же записи, но от имён: владелец, редактор, наблюдатель и токен агента.
type usersAdm struct {
	t   *testing.T
	srv *httptest.Server
	out strings.Builder
	cl  *http.Client
}

func (u *usersAdm) do(name string, s *sess, method, path string, body any) []byte {
	u.t.Helper()
	var first []byte
	for _, lang := range []string{"en", "ru"} {
		fmt.Fprintf(&u.out, "## %s [%s]\n", name, lang)
		var rd io.Reader
		if body != nil {
			j, _ := json.Marshal(body)
			rd = bytes.NewReader(j)
		}
		req, _ := http.NewRequest(method, u.srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		if s != nil {
			req.AddCookie(s.cookie)
		} else {
			req.Header.Set("Authorization", "Bearer "+usersToken)
		}
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
		resp, err := u.cl.Do(req)
		if err != nil {
			u.t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		fmt.Fprintf(&u.out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
		if first == nil {
			first = raw
		}
	}
	return first
}

// once — запись, которой нужен номер: только en.
func (u *usersAdm) once(name string, s *sess, method, path string, body any) int64 {
	u.t.Helper()
	fmt.Fprintf(&u.out, "## %s [en]\n", name)
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, u.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if s != nil {
		req.AddCookie(s.cookie)
	} else {
		req.Header.Set("Authorization", "Bearer "+usersToken)
	}
	resp, err := u.cl.Do(req)
	if err != nil {
		u.t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	fmt.Fprintf(&u.out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
	var o objID
	json.Unmarshal(raw, &o)
	return o.ID
}

func (u *usersAdm) mcpTool(name, tool string, args map[string]any, lang string) {
	u.t.Helper()
	fmt.Fprintf(&u.out, "## mcp %s [%s]\n", name, lang)
	a := map[string]any{}
	for k, v := range args {
		a[k] = v
	}
	if lang == "ru" {
		a["lang"] = "ru"
	}
	txt, isErr := toolText(u.t, mcpAuth(u.t, u.srv, "tools/call", map[string]any{"name": tool, "arguments": a}))
	fmt.Fprintf(&u.out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
}

func (u *usersAdm) mcpBoth(name, tool string, args map[string]any) {
	u.t.Helper()
	u.mcpTool(name, tool, args, "en")
	u.mcpTool(name, tool, args, "ru")
}

func TestAdminRightsCorpus(t *testing.T) {
	srv, st := usersServer(t)
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	for _, p := range []string{"doska", "tracker"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	ua, _ := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	ub, _ := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bob-password-123"})
	st.SetMember(ctx, "doska", ua.ID, store.RoleEditor)
	st.SetMember(ctx, "doska", ub.ID, store.RoleViewer)
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	bob := mustLogin(t, srv, "bob", "bob-password-123")
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	u := &usersAdm{t: t, srv: srv, cl: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	task := func(project, title string) int64 {
		tk, err := st.Create(ctx, store.NewTask{Title: title, Project: project, Author: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}
	d1 := task("doska", "Доска раз")
	task("tracker", "Трекер")

	// Записи настроек доступны только администратору: редактор и наблюдатель получают 403.
	for _, who := range []struct {
		n string
		s *sess
	}{{"editor", alice}, {"viewer", bob}} {
		u.do(who.n+" creates project", who.s, "POST", "/api/projects", map[string]any{"key": "nope", "author": who.n})
		u.do(who.n+" updates project", who.s, "PATCH", "/api/projects/doska", map[string]any{"name": "x", "author": who.n})
		u.do(who.n+" archives project", who.s, "POST", "/api/projects/doska/archive", map[string]any{"confirm": true, "author": who.n})
		u.do(who.n+" unarchives project", who.s, "POST", "/api/projects/doska/unarchive", map[string]any{"author": who.n})
		u.do(who.n+" deletes project", who.s, "DELETE", "/api/projects/tracker?delete_tasks=1&author="+who.n, nil)
		u.do(who.n+" creates workflow", who.s, "POST", "/api/workflows", map[string]any{"name": "W", "statuses": flowStatuses(), "author": who.n})
		u.do(who.n+" saves workflow", who.s, "PUT", "/api/workflows/1", map[string]any{"name": "W", "statuses": flowStatuses(), "dry_run": true, "author": who.n})
		u.do(who.n+" deletes workflow", who.s, "DELETE", "/api/workflows/1?author="+who.n, nil)
		u.do(who.n+" sets project workflow", who.s, "POST", "/api/projects/doska/workflow", map[string]any{"workflow_id": 1, "dry_run": true, "author": who.n})
		u.do(who.n+" creates label", who.s, "POST", "/api/labels", map[string]any{"key": "ui", "author": who.n})
		u.do(who.n+" updates label", who.s, "PATCH", "/api/labels/ui", map[string]any{"name": "x", "author": who.n})
		u.do(who.n+" merges label", who.s, "POST", "/api/labels/ui/merge", map[string]any{"into": "ux", "author": who.n})
		u.do(who.n+" deletes label", who.s, "DELETE", "/api/labels/ui?author="+who.n, nil)
		u.do(who.n+" sets board", who.s, "PUT", "/api/projects/doska/board", map[string]any{"show_backlog": false, "author": who.n})
		u.do(who.n+" sets checklists", who.s, "PUT", "/api/projects/doska/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}})
		u.do(who.n+" creates version", who.s, "POST", "/api/projects/doska/versions", map[string]any{"name": "1.0", "author": who.n})
		u.do(who.n+" updates version", who.s, "PATCH", "/api/versions/1", map[string]any{"name": "1.1", "author": who.n})
		u.do(who.n+" releases version", who.s, "POST", "/api/versions/1/release", map[string]any{"move_to": "none", "author": who.n})
		u.do(who.n+" unreleases version", who.s, "POST", "/api/versions/1/unrelease", map[string]any{"author": who.n})
		u.do(who.n+" deletes version", who.s, "DELETE", "/api/versions/1?author="+who.n, nil)
		u.do(who.n+" reads audit", who.s, "GET", "/api/audit", nil)
	}
	// Владелец пишет всё; чужие проекты ему видны.
	proj := u.once("owner creates project", owner, "POST", "/api/projects", map[string]any{"key": "ops", "name": "Ops"})
	_ = proj
	v := u.once("owner creates version", owner, "POST", "/api/projects/doska/versions", map[string]any{"name": "1.0"})
	_ = d1
	u.do("owner releases version", owner, "POST", fmt.Sprintf("/api/versions/%d/release", v), map[string]any{"move_to": "none"})
	u.do("owner unreleases version", owner, "POST", fmt.Sprintf("/api/versions/%d/unrelease", v), map[string]any{})

	// Фильтры: чужой, владельца, свой — по токену агента и из интерфейса.
	af := u.once("agent saves filter", nil, "POST", "/api/filters?author=claude-a", map[string]any{"name": "Агентский", "jql": "project = doska", "author": "claude-a"})
	of := u.once("owner saves filter", owner, "POST", "/api/filters", map[string]any{"name": "Владельца", "jql": "project = tracker"})
	uf := u.once("editor saves filter", alice, "POST", "/api/filters", map[string]any{"name": "Алисин", "jql": "project = doska", "author": "alice"})
	_ = uf
	fpath := func(id int64) string { return fmt.Sprintf("/api/filters/%d", id) }
	u.do("other agent edits filter", nil, "PATCH", fpath(af)+"?author=claude-b", map[string]any{"name": "Чужой", "author": "claude-b"})
	u.do("agent edits owners filter", nil, "PATCH", fpath(of)+"?author=claude-a", map[string]any{"name": "Подмена", "author": "claude-a"})
	u.do("agent deletes owners filter", nil, "DELETE", fpath(of)+"?author=claude-a", nil)
	u.do("other agent deletes filter", nil, "DELETE", fpath(af)+"?author=claude-b", nil)
	u.do("agent edits own filter", nil, "PATCH", fpath(af)+"?author=claude-a", map[string]any{"jql": "project = tracker", "author": "claude-a"})
	u.do("editor edits owners filter", alice, "PATCH", fpath(of), map[string]any{"name": "Подмена alice", "author": "alice"})
	u.do("editor deletes owners filter", alice, "DELETE", fpath(of)+"?author=alice", nil)
	u.do("owner edits foreign filter", owner, "PATCH", fpath(af), map[string]any{"name": "Правка владельца"})
	u.do("owner deletes foreign filter", owner, "DELETE", fpath(af), nil)
	u.do("agent deletes own filter", nil, "DELETE", fpath(uf)+"?author=alice", nil)
	u.mcpTool("mcp agent saves", "save_filter", map[string]any{"author": "claude-a", "name": "Агент mcp", "jql": "project = doska"}, "en")
	u.mcpBoth("mcp other agent replaces", "save_filter", map[string]any{"author": "claude-b", "name": "Агент mcp", "jql": "project = tracker"})
	u.mcpBoth("mcp agent replaces owners", "save_filter", map[string]any{"author": "claude-a", "name": "Владельца", "jql": "project = doska"})
	u.mcpBoth("mcp other agent deletes", "delete_filter", map[string]any{"author": "claude-b", "filter": "Агент mcp"})
	u.mcpTool("mcp agent deletes own", "delete_filter", map[string]any{"author": "claude-a", "filter": "Агент mcp"}, "en")

	// Агентский токен — не администратор интерфейса, но настройки пишет (RequireAdmin пускает токен).
	u.mcpTool("mcp agent creates label", "create_label", map[string]any{"author": "claude-a", "key": "mcp-l"}, "en")
	u.mcpBoth("mcp agent label exists", "create_label", map[string]any{"author": "claude-a", "key": "mcp-l"})

	dumpAdmin(t, st, &u.out)
	compareAdminGolden(t, "admin_rights", stableItemIDs(stableStamps(u.out.String())))
}
