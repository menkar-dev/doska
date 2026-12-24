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
	"github.com/menkar-dev/doska/internal/workflow"
)

// Планирование спринта (POST /api/sprints/{id}/plan и MCP plan_sprint): добавление, вынимание,
// отказ «не в этом спринте», пробный прогон, отмена с if_updated_at, частичный отказ, итоги спринта.
// Ответы и дамп таблиц — байт в байт. Обновить эталон:
// UPDATE_GOLDEN=1 go test ./internal/web -run TestPlanCorpus (на SQLite и с -tags pg).
func TestPlanCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return day }
	ctx := context.Background()

	strict, err := st.CreateWorkflow(ctx, store.WorkflowInput{Name: "Strict", Author: "test",
		Statuses: []workflow.WStatus{
			{Key: "todo", Label: "Backlog", Color: "#868e96", Category: "backlog"},
			{Key: "ready", Label: "To Do", Color: "#495057", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Color: "#3b5bdb", Category: "active"},
			{Key: "review", Label: "Code Review", Color: "#0c8599", Category: "active"},
			{Key: "qa", Label: "Testing", Color: "#5f3dc4", Category: "active"},
			{Key: "waiting_owner", Label: "Waiting for Owner", Color: "#b54708", Category: "waiting", WaitsOwner: true},
			{Key: "waiting_device", Label: "Waiting for Device", Color: "#7048e8", Category: "waiting"},
			{Key: "done", Label: "Done", Color: "#2b8a3e", Category: "done"},
			{Key: "cancelled", Label: "Won't Do", Color: "#adb5bd", Category: "cancelled"},
		},
		Transitions: strictGraph()})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.ProjectInput{{Key: "infra", WorkflowID: strict.ID}, {Key: "dor", WorkflowID: strict.ID}} {
		p.Author = "test"
		if _, err := st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	var out strings.Builder
	type obj struct {
		ID int64 `json:"id"`
	}
	rest := func(name, path string, body any, lang string) {
		t.Helper()
		fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if lang == "ru" {
			req.AddCookie(&http.Cookie{Name: langCookie, Value: "ru"})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(&out, "-- POST %s %d\n%s\n", path, resp.StatusCode, raw)
	}
	both := func(name, path string, body map[string]any) {
		t.Helper()
		rest(name, path, body, "en")
		rest(name, path, body, "ru")
	}
	mcp := func(name string, args map[string]any, lang string) {
		t.Helper()
		fmt.Fprintf(&out, "## mcp %s [%s]\n", name, lang)
		a := map[string]any{"author": "claude-dev"}
		for k, v := range args {
			a[k] = v
		}
		if lang == "ru" {
			a["lang"] = "ru"
		}
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "plan_sprint", "arguments": a}))
		fmt.Fprintf(&out, "-- mcp plan_sprint err=%v\n%s\n", isErr, txt)
	}
	mcpBoth := func(name string, args map[string]any) {
		t.Helper()
		mcp(name, args, "en")
		mcp(name, args, "ru")
	}
	mk := func(project, title string, extra map[string]any) int64 {
		t.Helper()
		body := map[string]any{"title": title, "project": project, "author": "claude-dev"}
		for k, v := range extra {
			body[k] = v
		}
		var o obj
		json.Unmarshal(call(t, srv, "POST", "/api/tasks", body, 201), &o)
		return o.ID
	}
	setup := func(id int64, body map[string]any) {
		t.Helper()
		body["author"] = "claude-dev"
		call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), body, 200)
	}
	plan := func(add, remove []int64, extra map[string]any) map[string]any {
		b := map[string]any{"add": add, "remove": remove, "author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	many := func(n int) []int64 {
		ids := make([]int64, n)
		for i := range ids {
			ids[i] = int64(i + 1)
		}
		return ids
	}

	var closed, active, planned obj
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Closed", "start_date": "2026-12-01", "end_date": "2026-12-02", "author": "claude-dev"}, 201), &closed)
	inClosed := mk("infra", "В закрытом", map[string]any{"estimate": 3})
	setup(inClosed, map[string]any{"sprint": fmt.Sprint(closed.ID)})
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", closed.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", closed.ID), map[string]any{"move_to": "backlog", "author": "claude-dev"}, 200)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint A", "start_date": "2026-12-03", "end_date": "2026-12-09", "capacity": 20, "author": "claude-dev"}, 201), &active)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint P", "start_date": "2026-12-10", "end_date": "2026-12-16", "capacity": 8, "author": "claude-dev"}, 201), &planned)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", active.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "PUT", "/api/projects/dor/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}}, 200)

	a := mk("infra", "Раз", map[string]any{"estimate": 2})
	b := mk("infra", "Два", map[string]any{"estimate": 3})
	c := mk("infra", "Три", map[string]any{"estimate": 5})
	d := mk("infra", "Четыре", map[string]any{"estimate": 1})
	e := mk("infra", "Пять", map[string]any{"estimate": 2})
	started := mk("infra", "Начатая", map[string]any{"estimate": 3})
	other := mk("infra", "В соседнем", map[string]any{"estimate": 1})
	dor1 := mk("dor", "DoR раз", nil)
	setup(dor1, map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Спека", "required": true}}}}})
	ghost := int64(99999)
	pp := fmt.Sprintf("/api/sprints/%d/plan", planned.ID)
	ap := fmt.Sprintf("/api/sprints/%d/plan", active.ID)

	// Добавление и вынимание: удачи, дубликаты, итоги спринта.
	both("add good", pp, plan([]int64{a, b}, nil, nil))
	rest("add duplicates", pp, plan([]int64{c, c}, nil, nil), "en")
	rest("add by keys", pp, map[string]any{"add": []any{fmt.Sprint(d)}, "author": "claude-dev"}, "en")
	rest("add into active sprint", ap, plan([]int64{e, started}, nil, nil), "en")
	rest("remove good", pp, plan(nil, []int64{d}, nil), "en")
	rest("add and remove", pp, plan([]int64{d}, []int64{c}, nil), "en")

	// Отказы: вынуть не из этого спринта, частичный отказ, все плохие, нет задачи.
	setup(other, map[string]any{"sprint": fmt.Sprint(active.ID)})
	both("remove not in sprint", pp, plan(nil, []int64{other}, nil))
	both("one bad among good", pp, plan([]int64{c}, []int64{other, ghost}, nil))
	both("all bad", pp, plan([]int64{ghost, inClosed}, []int64{other}, nil))
	both("unknown task", pp, plan([]int64{c, ghost}, nil, nil))
	both("same in add and remove", pp, plan([]int64{a}, []int64{a}, nil))
	both("nothing to do", pp, plan(nil, nil, nil))
	both("closed sprint", fmt.Sprintf("/api/sprints/%d/plan", closed.ID), plan([]int64{c}, nil, nil))
	both("unknown sprint", "/api/sprints/9999/plan", plan([]int64{c}, nil, nil))
	both("limit 501", pp, plan(many(501), nil, nil))
	both("dor warn", pp, plan([]int64{dor1}, nil, nil))
	rest("dor ack", pp, plan([]int64{dor1}, nil, map[string]any{"ack_warnings": true}), "en")

	// Пробный прогон: хорошие, плохие, ничего не пишется.
	rest("dry add", pp, plan([]int64{c, e}, nil, map[string]any{"dry_run": true}), "en")
	rest("dry remove", pp, plan(nil, []int64{a}, map[string]any{"dry_run": true}), "en")
	both("dry one bad", pp, plan([]int64{c}, []int64{other}, map[string]any{"dry_run": true}))

	// Отмена: начатая задача выходит без смены статуса, только с if_updated_at; чужое изменение — отказ.
	setup(started, map[string]any{"status": "in_progress"})
	const seen = "2026-12-01T10:00:00.000Z"
	const stale = "2020-01-01T00:00:00.000Z"
	both("remove started without undo", ap, plan(nil, []int64{started}, nil))
	both("undo without if_updated_at", ap, plan(nil, []int64{started}, map[string]any{"undo": true}))
	both("undo stale", ap, plan(nil, []int64{started}, map[string]any{"undo": true, "if_updated_at": map[string]string{fmt.Sprint(started): stale}}))
	both("if_updated_at for foreign task", ap, plan(nil, []int64{started}, map[string]any{"if_updated_at": map[string]string{fmt.Sprint(a): seen}}))
	both("if_updated_at bad key", ap, plan(nil, []int64{started}, map[string]any{"if_updated_at": map[string]string{"NOPE-1": seen}}))
	rest("undo dry", ap, plan(nil, []int64{started}, map[string]any{"undo": true, "dry_run": true, "if_updated_at": map[string]string{fmt.Sprint(started): seen}}), "en")
	rest("undo ok", ap, plan(nil, []int64{started}, map[string]any{"undo": true, "if_updated_at": map[string]string{fmt.Sprint(started): seen}}), "en")
	rest("add if_updated_at ok", pp, plan([]int64{started}, nil, map[string]any{"if_updated_at": map[string]string{fmt.Sprint(started): seen}}), "en")
	both("add if_updated_at stale", pp, plan([]int64{e}, nil, map[string]any{"if_updated_at": map[string]string{fmt.Sprint(e): stale}}))

	// MCP.
	mcpBoth("mcp add", map[string]any{"sprint": "Sprint P", "add": []any{c}})
	mcp("mcp add keys", map[string]any{"sprint": fmt.Sprint(planned.ID), "add": []any{"INF-5"}}, "en")
	mcp("mcp remove", map[string]any{"sprint": "next", "remove": []any{c}}, "en")
	mcpBoth("mcp remove not in sprint", map[string]any{"sprint": "Sprint P", "remove": []any{other}})
	mcpBoth("mcp one bad", map[string]any{"sprint": "Sprint P", "add": []any{c}, "remove": []any{other, ghost}})
	mcpBoth("mcp all bad", map[string]any{"sprint": "Sprint P", "add": []any{ghost}, "remove": []any{other}})
	mcp("mcp dry", map[string]any{"sprint": "Sprint P", "add": []any{c, e}, "dry_run": true}, "en")
	mcpBoth("mcp dry bad", map[string]any{"sprint": "Sprint P", "add": []any{c}, "remove": []any{other}, "dry_run": true})
	mcpBoth("mcp nothing", map[string]any{"sprint": "Sprint P"})
	mcpBoth("mcp closed sprint", map[string]any{"sprint": "Closed", "add": []any{c}})
	mcpBoth("mcp unknown sprint", map[string]any{"sprint": "Nope", "add": []any{c}})
	mcpBoth("mcp stale", map[string]any{"sprint": "Sprint P", "add": []any{e}, "if_updated_at": map[string]string{fmt.Sprint(e): stale}})
	mcpBoth("mcp dor warn", map[string]any{"sprint": "Sprint P", "add": []any{dor1}})
	mcp("mcp dor ack", map[string]any{"sprint": "Sprint P", "add": []any{dor1}, "ack_warnings": true}, "en")
	big := make([]any, 501)
	for i := range big {
		big[i] = i + 1
	}
	mcpBoth("mcp limit 501", map[string]any{"sprint": "Sprint P", "add": big})

	tables := append([]struct{ name, order string }{}, scenarioTables...)
	tables = append(tables,
		struct{ name, order string }{"task_links", "kind, src, dst"},
		struct{ name, order string }{"watchers", "task_id, who"},
		struct{ name, order string }{"sprints", "id"})
	for _, tb := range tables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableStamps(stableItemIDs(out.String()))
	gold := filepath.Join("testdata", "golden_plan_"+scenarioBackend+".txt")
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
		t.Fatalf("планирование разошлось с эталоном (см. %s.got)", gold)
	}
}
