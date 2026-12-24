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

// Пакетная правка и командное окно: REST (/api/tasks/bulk, /api/command) и MCP (bulk_update, apply_command),
// на английском и русском. Каждый отказ и удача корпуса, откат при частичном отказе, пробный прогон,
// потолок пакета, ошибки разбора команды и эффекты (журнал, блокеры, уведомления) — ответы и дамп таблиц байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run TestBulkCorpus (на SQLite и с -tags pg).
func TestBulkCorpus(t *testing.T) {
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
	for _, p := range []store.ProjectInput{{Key: "infra", WorkflowID: strict.ID}, {Key: "old"}, {Key: "dor", WorkflowID: strict.ID}, {Key: "side", WorkflowID: strict.ID}} {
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
	// rest пишет запрос и ответ в эталон; lang=ru — кука tb_lang.
	rest := func(name, method, path string, body any, lang string) []byte {
		t.Helper()
		fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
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
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
		return raw
	}
	// restBoth — тот же запрос на обоих языках: тексты отказов в эталоне и по-английски, и по-русски.
	restBoth := func(name, method, path string, body map[string]any) {
		t.Helper()
		rest(name, method, path, body, "en")
		rest(name, method, path, body, "ru")
	}
	mcp := func(name, tool string, args map[string]any, lang string) {
		t.Helper()
		fmt.Fprintf(&out, "## mcp %s [%s]\n", name, lang)
		a := map[string]any{"author": "claude-dev"}
		for k, v := range args {
			a[k] = v
		}
		if lang == "ru" {
			a["lang"] = "ru"
		}
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": tool, "arguments": a}))
		fmt.Fprintf(&out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
	}
	mcpBoth := func(name, tool string, args map[string]any) {
		t.Helper()
		mcp(name, tool, args, "en")
		mcp(name, tool, args, "ru")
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
	bulk := func(ids []int64, extra map[string]any) map[string]any {
		b := map[string]any{"ids": ids, "author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	cmd := func(ids []int64, text string, extra map[string]any) map[string]any {
		b := map[string]any{"ids": ids, "command": text, "author": "claude-dev"}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}

	// Спринты: закрытый с одной сделанной задачей, идущий и запланированный.
	var closed, active, plan obj
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Closed", "start_date": "2026-12-01", "end_date": "2026-12-02", "author": "claude-dev", "capacity": 10}, 201), &closed)
	inClosed := mk("infra", "Сделана в закрытом", map[string]any{"estimate": 3})
	setup(inClosed, map[string]any{"sprint": fmt.Sprint(closed.ID)})
	for _, s := range []string{"in_progress", "qa", "done"} {
		setup(inClosed, map[string]any{"status": s})
	}
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", closed.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", closed.ID), map[string]any{"move_to": "backlog", "author": "claude-dev"}, 200)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint A", "start_date": "2026-12-03", "end_date": "2026-12-09", "capacity": 20, "author": "claude-dev"}, 201), &active)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint P", "start_date": "2026-12-10", "end_date": "2026-12-16", "capacity": 8, "author": "claude-dev"}, 201), &plan)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", active.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "POST", "/api/labels", map[string]any{"key": "known", "author": "claude-dev"}, 201)
	call(t, srv, "POST", "/api/labels", map[string]any{"key": "other", "author": "claude-dev"}, 201)
	call(t, srv, "PUT", "/api/projects/dor/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}}, 200)

	t1 := mk("infra", "Первая", map[string]any{"estimate": 2})
	t2 := mk("infra", "Вторая", map[string]any{"estimate": 3, "tags": []string{"known", "other"}})
	t3 := mk("infra", "Третья", map[string]any{"estimate": 5})
	t4 := mk("infra", "Четвёртая", map[string]any{"estimate": 1})
	t5 := mk("infra", "Пятая", map[string]any{"estimate": 2})
	t6 := mk("infra", "Шестая", nil)
	t7 := mk("infra", "Седьмая", nil)
	t8 := mk("infra", "Восьмая", nil)
	inArchive := mk("old", "В архиве", nil)
	if _, err := st.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}
	ghost := int64(99999)

	// Хорошие: поля, метки (у t2 уже есть), комментарий с упоминанием.
	restBoth("good fields", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2, t3}, map[string]any{"priority": "P2", "assignee": "claude-qa", "add_labels": []string{"known"}, "comment": "массово, @claude-review"}))
	rest("good remove labels", "POST", "/api/tasks/bulk", bulk([]int64{t2}, map[string]any{"remove_labels": []string{"other"}}), "en")
	rest("good add and remove labels", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2}, map[string]any{"add_labels": []string{"other"}, "remove_labels": []string{"known"}}), "en")
	rest("good new label created", "POST", "/api/tasks/bulk", bulk([]int64{t3}, map[string]any{"add_labels": []string{"fresh"}, "create_labels": true}), "en")
	rest("good clear assignee, estimate, version none", "POST", "/api/tasks/bulk", bulk([]int64{t1, t3}, map[string]any{"assignee": "", "estimate": 0, "fix_version": "-"}), "en")
	rest("good short", "POST", "/api/tasks/bulk?short=1", bulk([]int64{t1, t2}, map[string]any{"priority": "P1", "estimate": 3}), "en")
	rest("good duplicates in list", "POST", "/api/tasks/bulk", bulk([]int64{t4, t4, t5}, map[string]any{"priority": "P0"}), "en")
	rest("good by keys", "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"INF-5", fmt.Sprint(t5)}, "priority": "P3", "author": "claude-dev"}, "en")
	restBoth("good status", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2}, map[string]any{"status": "ready"}))
	restBoth("good category", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2, t3}, map[string]any{"category": "active"}))
	rest("good sprint into planned", "POST", "/api/tasks/bulk", bulk([]int64{t4, t5}, map[string]any{"sprint": fmt.Sprint(plan.ID)}), "en")
	rest("good sprint current by name", "POST", "/api/tasks/bulk", bulk([]int64{t6}, map[string]any{"sprint": "current"}), "en")
	rest("good sprint leave", "POST", "/api/tasks/bulk", bulk([]int64{t5}, map[string]any{"sprint": "backlog"}), "en")
	rest("good type and parent", "POST", "/api/tasks/bulk", bulk([]int64{t7}, map[string]any{"type": "epic"}), "en")
	rest("good parent set", "POST", "/api/tasks/bulk", bulk([]int64{t8, t5}, map[string]any{"parent": fmt.Sprint(t7)}), "en")
	rest("good parent clear", "POST", "/api/tasks/bulk", bulk([]int64{t5}, map[string]any{"parent": "none"}), "en")

	// Одна плохая среди хороших: ни одна из хороших не меняется, отказ называет плохую.
	restBoth("one bad: transition refused", "POST", "/api/tasks/bulk", bulk([]int64{t1, t7, t3}, map[string]any{"status": "in_progress", "priority": "P1", "comment": "не должно остаться"}))
	restBoth("one bad: unknown status", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2}, map[string]any{"status": "nope"}))
	restBoth("one bad: closed sprint", "POST", "/api/tasks/bulk", bulk([]int64{t4, inClosed}, map[string]any{"sprint": fmt.Sprint(closed.ID), "priority": "P2"}))
	restBoth("one bad: sprint of a done task", "POST", "/api/tasks/bulk", bulk([]int64{t4, inClosed}, map[string]any{"sprint": fmt.Sprint(plan.ID)}))
	restBoth("one bad: archived project", "POST", "/api/tasks/bulk", bulk([]int64{t4, inArchive}, map[string]any{"priority": "P1"}))
	restBoth("one bad: unknown task", "POST", "/api/tasks/bulk", bulk([]int64{t4, ghost, t5}, map[string]any{"priority": "P1"}))
	restBoth("one bad: unknown sprint", "POST", "/api/tasks/bulk", bulk([]int64{t4, t5}, map[string]any{"sprint": "999"}))
	restBoth("one bad: epic gets parent", "POST", "/api/tasks/bulk", bulk([]int64{t8, t7}, map[string]any{"parent": fmt.Sprint(t8)}))
	restBoth("one bad: bad estimate", "POST", "/api/tasks/bulk", bulk([]int64{t4, t5}, map[string]any{"estimate": 4}))
	restBoth("one bad: unknown label", "POST", "/api/tasks/bulk", bulk([]int64{t4, t5}, map[string]any{"add_labels": []string{"nolabel"}}))
	restBoth("one bad: released version unknown", "POST", "/api/tasks/bulk", bulk([]int64{t4, t5}, map[string]any{"fix_version": "9.9"}))
	restBoth("category backlog reopens a done task", "POST", "/api/tasks/bulk", bulk([]int64{t4, inClosed}, map[string]any{"category": "backlog"}))
	restBoth("one bad: category unknown", "POST", "/api/tasks/bulk", bulk([]int64{t4}, map[string]any{"category": "weird"}))
	restBoth("category waiting", "POST", "/api/tasks/bulk", bulk([]int64{t4, t5}, map[string]any{"category": "waiting"}))

	// Все плохие.
	restBoth("all bad", "POST", "/api/tasks/bulk", bulk([]int64{t7, ghost, inArchive, inClosed}, map[string]any{"status": "done"}))
	restBoth("all bad parent", "POST", "/api/tasks/bulk", bulk([]int64{t7, t8}, map[string]any{"parent": "99999"}))

	// DoR/DoD: предупреждение пакетом, подтверждение, блок.
	d1 := mk("dor", "DoR раз", nil)
	d2 := mk("dor", "DoR два", nil)
	d3 := mk("dor", "DoR три, без пунктов", nil)
	for _, id := range []int64{d1, d2} {
		setup(id, map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Спека", "required": true}}}}})
	}
	restBoth("dor warn without ack", "POST", "/api/tasks/bulk", bulk([]int64{d1, d2, d3}, map[string]any{"status": "ready"}))
	restBoth("dor warn plus hard failure", "POST", "/api/tasks/bulk", bulk([]int64{d1, d3, ghost}, map[string]any{"status": "ready"}))
	rest("dor warn with ack", "POST", "/api/tasks/bulk", bulk([]int64{d1, d2, d3}, map[string]any{"status": "ready", "ack_warnings": true}), "en")
	rest("dor warn with ack short", "POST", "/api/tasks/bulk?short=1", bulk([]int64{d1}, map[string]any{"priority": "P0"}), "en")

	// Пробный прогон: те же проверки, ничего не пишется; итоги спринтов.
	rest("dry good sprint", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2, t3}, map[string]any{"sprint": fmt.Sprint(plan.ID), "dry_run": true}), "en")
	rest("dry good status short", "POST", "/api/tasks/bulk?short=1", bulk([]int64{t1, t2}, map[string]any{"status": "in_progress", "dry_run": true}), "en")
	rest("dry good labels", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2}, map[string]any{"add_labels": []string{"brandnew"}, "create_labels": true, "dry_run": true}), "en")
	restBoth("dry one bad", "POST", "/api/tasks/bulk", bulk([]int64{t1, t7}, map[string]any{"status": "in_progress", "dry_run": true}))
	rest("dry category", "POST", "/api/tasks/bulk", bulk([]int64{t1, t2, t3}, map[string]any{"category": "done", "dry_run": true}), "en")
	rest("dry warn with ack", "POST", "/api/tasks/bulk", bulk([]int64{d1, d2, d3}, map[string]any{"status": "in_progress", "ack_warnings": true, "dry_run": true}), "en")

	// Потолок и предпосылки пакета.
	many := make([]int64, 501)
	for i := range many {
		many[i] = int64(i + 1)
	}
	exact := make([]int64, 500)
	for i := range exact {
		exact[i] = ghost
	}
	restBoth("limit 501", "POST", "/api/tasks/bulk", bulk(many, map[string]any{"priority": "P1"}))
	restBoth("limit 500 of unknown tasks", "POST", "/api/tasks/bulk", bulk(exact[:3], map[string]any{"priority": "P1"}))
	restBoth("empty list", "POST", "/api/tasks/bulk", bulk([]int64{}, map[string]any{"priority": "P1"}))
	restBoth("nothing to change", "POST", "/api/tasks/bulk", bulk([]int64{t1}, nil))
	restBoth("status and category", "POST", "/api/tasks/bulk", bulk([]int64{t1}, map[string]any{"status": "ready", "category": "active"}))
	restBoth("label both ways", "POST", "/api/tasks/bulk", bulk([]int64{t1}, map[string]any{"add_labels": []string{"known"}, "remove_labels": []string{"known"}}))
	restBoth("unknown key in list", "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"NOPE-1"}, "priority": "P1", "author": "claude-dev"})
	restBoth("bad priority", "POST", "/api/tasks/bulk", bulk([]int64{t1}, map[string]any{"priority": "urgent"}))
	restBoth("bad parent value", "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{t1}, "parent": true, "author": "claude-dev"})

	// Команда: разбор, удачи, отказы, пробный прогон, потолок.
	restBoth("command parse error word", "POST", "/api/command", cmd([]int64{t1}, "colour red", nil))
	restBoth("command parse error value", "POST", "/api/command", cmd([]int64{t1}, "priority urgent", nil))
	restBoth("command parse error position", "POST", "/api/command", cmd([]int64{t1}, "state ready priority", nil))
	restBoth("command parse empty", "POST", "/api/command", cmd([]int64{t1}, "   ", nil))
	restBoth("command parse label both", "POST", "/api/command", cmd([]int64{t1}, "tag ui untag ui", nil))
	restBoth("command good", "POST", "/api/command", cmd([]int64{t1, t2}, "priority P1 tag known", nil))
	restBoth("command good for me", "POST", "/api/command", cmd([]int64{t1, t2}, "for me", map[string]any{"comment": "команда"}))
	rest("command good sprint before state", "POST", "/api/command", cmd([]int64{t4}, "sprint current state ready", nil), "en")
	rest("command good sprint next", "POST", "/api/command", cmd([]int64{t8}, "sprint next", nil), "en")
	rest("command good version and estimate", "POST", "/api/command", cmd([]int64{t8}, "estimate 5 version none type task", nil), "en")
	restBoth("command bad status", "POST", "/api/command", cmd([]int64{t1, t6}, "state done", nil))
	restBoth("command all bad", "POST", "/api/command", cmd([]int64{t7, ghost, inArchive}, "state done", nil))
	restBoth("command new label refused", "POST", "/api/command", cmd([]int64{t1}, "tag brandnew2", nil))
	rest("command new label created", "POST", "/api/command", cmd([]int64{t1}, "tag brandnew2", map[string]any{"create_labels": true}), "en")
	rest("command dry good", "POST", "/api/command", cmd([]int64{t1, t2}, "sprint next", map[string]any{"dry_run": true}), "en")
	restBoth("command dry bad", "POST", "/api/command", cmd([]int64{t1, t7}, "state in progress", map[string]any{"dry_run": true}))
	restBoth("command limit 501", "POST", "/api/command", cmd(many, "priority P1", nil))
	restBoth("command empty list", "POST", "/api/command", cmd([]int64{}, "priority P1", nil))
	rest("command dor ack", "POST", "/api/command", cmd([]int64{d3}, "state in progress", map[string]any{"ack_warnings": true}), "en")

	// Эффекты пакета: журнал, блокеры, упоминания, уведомления.
	blk := mk("side", "Блокер", map[string]any{"assignee": "claude-review"})
	dep1 := mk("side", "Зависимая раз", map[string]any{"blocked_by": []int64{blk}, "assignee": "claude-qa"})
	dep2 := mk("side", "Зависимая два", map[string]any{"blocked_by": []int64{blk}, "assignee": "claude-review"})
	_, _ = dep1, dep2
	setup(blk, map[string]any{"status": "ready"})
	setup(blk, map[string]any{"status": "in_progress"})
	setup(blk, map[string]any{"status": "qa"})
	rest("effects close blocker", "POST", "/api/tasks/bulk", bulk([]int64{blk}, map[string]any{"status": "done", "comment": "закрыто, @claude-ba"}), "en")
	rest("effects reopen blocker", "POST", "/api/tasks/bulk", bulk([]int64{blk}, map[string]any{"status": "todo"}), "en")
	rest("effects command close blocker", "POST", "/api/command", cmd([]int64{blk}, "state ready", nil), "en")
	rest("effects assignee change notifies", "POST", "/api/tasks/bulk", bulk([]int64{dep1, dep2}, map[string]any{"assignee": "claude-ba", "comment": "переназначены @claude-qa"}), "en")
	rest("effects refused batch leaves no events", "POST", "/api/tasks/bulk", bulk([]int64{dep1, ghost}, map[string]any{"assignee": "claude-qa", "comment": "не должно остаться @claude-review"}), "en")

	// MCP.
	mcpBoth("mcp bulk good", "bulk_update", map[string]any{"ids": []any{t1, t2}, "priority": "P2", "add_labels": []string{"known"}, "comment": "из MCP"})
	mcp("mcp bulk good verbose", "bulk_update", map[string]any{"ids": []any{t1, t2}, "assignee": "claude-qa", "verbose": true}, "en")
	mcp("mcp bulk good keys", "bulk_update", map[string]any{"ids": []any{"INF-5", fmt.Sprint(t5)}, "priority": "P1"}, "en")
	mcp("mcp bulk status", "bulk_update", map[string]any{"ids": []any{t1, t2}, "status": "in_progress"}, "en")
	mcp("mcp bulk category", "bulk_update", map[string]any{"ids": []any{t1, t2, t3}, "category": "active"}, "en")
	mcp("mcp bulk sprint", "bulk_update", map[string]any{"ids": []any{t4, t5}, "sprint": "next"}, "en")
	mcpBoth("mcp bulk one bad", "bulk_update", map[string]any{"ids": []any{t4, t7, t5}, "status": "in_progress"})
	mcpBoth("mcp bulk one bad closed sprint", "bulk_update", map[string]any{"ids": []any{t4, inClosed}, "sprint": fmt.Sprint(closed.ID)})
	mcpBoth("mcp bulk one bad archived", "bulk_update", map[string]any{"ids": []any{t4, inArchive}, "priority": "P0"})
	mcpBoth("mcp bulk one bad unknown task", "bulk_update", map[string]any{"ids": []any{t4, ghost}, "priority": "P0"})
	mcpBoth("mcp bulk all bad", "bulk_update", map[string]any{"ids": []any{t7, ghost, inArchive}, "status": "done"})
	mcpBoth("mcp bulk dor warn", "bulk_update", map[string]any{"ids": []any{d1, d2}, "status": "review"})
	mcp("mcp bulk dry good", "bulk_update", map[string]any{"ids": []any{t1, t2}, "sprint": fmt.Sprint(plan.ID), "dry_run": true}, "en")
	mcp("mcp bulk dry good verbose", "bulk_update", map[string]any{"ids": []any{t1, t2}, "sprint": fmt.Sprint(plan.ID), "dry_run": true, "verbose": true}, "en")
	mcpBoth("mcp bulk dry bad", "bulk_update", map[string]any{"ids": []any{t1, t7}, "status": "review", "dry_run": true})
	mcpBoth("mcp bulk limit 501", "bulk_update", map[string]any{"ids": anyIDs(many), "priority": "P1"})
	mcpBoth("mcp bulk empty", "bulk_update", map[string]any{"ids": []any{}, "priority": "P1"})
	mcpBoth("mcp bulk nothing", "bulk_update", map[string]any{"ids": []any{t1}})
	mcpBoth("mcp bulk status and category", "bulk_update", map[string]any{"ids": []any{t1}, "status": "ready", "category": "active"})
	mcpBoth("mcp bulk label both", "bulk_update", map[string]any{"ids": []any{t1}, "add_labels": []string{"a"}, "remove_labels": []string{"a"}})
	mcpBoth("mcp bulk unknown key", "bulk_update", map[string]any{"ids": []any{"NOPE-1"}, "priority": "P1"})
	mcp("mcp bulk no author", "bulk_update", map[string]any{"ids": []any{t1}, "priority": "P1", "author": ""}, "en")
	mcpBoth("mcp command good", "apply_command", map[string]any{"ids": []any{t1, t2}, "command": "priority P3 tag other"})
	mcp("mcp command sprint before state", "apply_command", map[string]any{"ids": []any{t5}, "command": "sprint current state ready"}, "en")
	mcpBoth("mcp command parse error", "apply_command", map[string]any{"ids": []any{t1}, "command": "state ready colour red"})
	mcpBoth("mcp command parse error value", "apply_command", map[string]any{"ids": []any{t1}, "command": "priority urgent"})
	mcpBoth("mcp command parse label both", "apply_command", map[string]any{"ids": []any{t1}, "command": "tag ui untag ui"})
	mcpBoth("mcp command one bad", "apply_command", map[string]any{"ids": []any{t1, t7}, "command": "state review"})
	mcpBoth("mcp command all bad", "apply_command", map[string]any{"ids": []any{t7, ghost, inArchive}, "command": "state done"})
	mcpBoth("mcp command new label", "apply_command", map[string]any{"ids": []any{t1}, "command": "tag brandnew3"})
	mcp("mcp command new label created", "apply_command", map[string]any{"ids": []any{t1}, "command": "tag brandnew3", "create_labels": true}, "en")
	mcp("mcp command dry good", "apply_command", map[string]any{"ids": []any{t1, t2}, "command": "sprint next", "dry_run": true}, "en")
	mcpBoth("mcp command dry bad", "apply_command", map[string]any{"ids": []any{t1, t7}, "command": "state review", "dry_run": true})
	mcpBoth("mcp command limit 501", "apply_command", map[string]any{"ids": anyIDs(many), "command": "priority P1"})
	mcpBoth("mcp command empty", "apply_command", map[string]any{"ids": []any{}, "command": "priority P1"})
	mcpBoth("mcp command empty text", "apply_command", map[string]any{"ids": []any{t1}, "command": ""})
	mcp("mcp command close blocker", "apply_command", map[string]any{"ids": []any{blk}, "command": "state in progress"}, "en")
	mcp("mcp command no author", "apply_command", map[string]any{"ids": []any{t1}, "command": "priority P1", "author": ""}, "en")

	tables := append([]struct{ name, order string }{}, scenarioTables...)
	tables = append(tables,
		struct{ name, order string }{"task_links", "kind, src, dst"},
		struct{ name, order string }{"task_tags", "task_id, tag"},
		struct{ name, order string }{"labels", "key"},
		struct{ name, order string }{"watchers", "task_id, who"},
		struct{ name, order string }{"sprints", "id"})
	for _, tb := range tables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableStamps(stableItemIDs(out.String()))
	gold := filepath.Join("testdata", "golden_bulk_"+scenarioBackend+".txt")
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
		t.Fatalf("пакетная правка разошлась с эталоном (см. %s.got)", gold)
	}
}

func anyIDs(ids []int64) []any {
	out := make([]any, len(ids))
	for i, v := range ids {
		out[i] = v
	}
	return out
}

// Права принципала в пакете и команде: проект назначения, новый родитель, чужой проект. Только REST:
// сессии нет у MCP, там принципала нет.
func TestBulkRightsCorpus(t *testing.T) {
	srv, st := usersServer(t)
	ctx := context.Background()
	for _, p := range []string{"doska", "tracker", "ops"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	mkTask := func(project, title string) int64 {
		task, err := st.Create(ctx, store.NewTask{Title: title, Project: project, Author: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	d1, d2, tr, ops := mkTask("doska", "Доска раз"), mkTask("doska", "Доска два"), mkTask("tracker", "Трекер"), mkTask("ops", "Операции")
	ua, _ := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	ub, _ := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bob-password-123"})
	st.SetMember(ctx, "doska", ua.ID, store.RoleEditor)
	st.SetMember(ctx, "tracker", ua.ID, store.RoleViewer)
	st.SetMember(ctx, "tracker", ub.ID, store.RoleEditor)
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	bob := mustLogin(t, srv, "bob", "bob-password-123")
	owner := mustLogin(t, srv, "owner", "owner-password-1")

	var out strings.Builder
	do := func(name string, s *sess, path string, body map[string]any) {
		t.Helper()
		for _, lang := range []string{"en", "ru"} {
			fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
			b, _ := json.Marshal(body)
			req, _ := http.NewRequest("POST", srv.URL+path, bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(s.cookie)
			req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
			resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			fmt.Fprintf(&out, "-- POST %s %d\n%s\n", path, resp.StatusCode, raw)
		}
	}
	b := func(ids []int64, extra map[string]any) map[string]any {
		m := map[string]any{"ids": ids}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	do("editor good", alice, "/api/tasks/bulk", b([]int64{d1, d2}, map[string]any{"priority": "P1", "author": "alice"}))
	do("editor reaches viewer project", alice, "/api/tasks/bulk", b([]int64{d1, tr}, map[string]any{"priority": "P2", "author": "alice"}))
	do("editor reaches invisible project", alice, "/api/tasks/bulk", b([]int64{d1, ops}, map[string]any{"priority": "P2", "author": "alice"}))
	do("editor moves out to viewer project", alice, "/api/tasks/bulk", b([]int64{d1}, map[string]any{"parent": fmt.Sprint(tr), "author": "alice"}))
	do("editor parent invisible", alice, "/api/tasks/bulk", b([]int64{d1}, map[string]any{"parent": fmt.Sprint(ops), "author": "alice"}))
	do("editor parent own", alice, "/api/tasks/bulk", b([]int64{d2}, map[string]any{"parent": fmt.Sprint(d1), "author": "alice"}))
	do("editor dry run on foreign", alice, "/api/tasks/bulk", b([]int64{tr}, map[string]any{"priority": "P2", "dry_run": true, "author": "alice"}))
	do("viewer-only member", bob, "/api/tasks/bulk", b([]int64{d1}, map[string]any{"priority": "P2", "author": "bob"}))
	do("command editor good", alice, "/api/command", map[string]any{"ids": []int64{d1, d2}, "command": "priority P3", "author": "alice"})
	do("command editor foreign", alice, "/api/command", map[string]any{"ids": []int64{d1, tr}, "command": "priority P3", "author": "alice"})
	do("command editor invisible", alice, "/api/command", map[string]any{"ids": []int64{ops}, "command": "priority P3", "author": "alice"})
	do("command editor parent invisible", alice, "/api/command", map[string]any{"ids": []int64{d1}, "command": fmt.Sprintf("parent %d", ops), "author": "alice"})
	do("owner good", owner, "/api/tasks/bulk", b([]int64{d1, tr, ops}, map[string]any{"priority": "P0", "author": "owner"}))
	do("owner command", owner, "/api/command", map[string]any{"ids": []int64{d1, tr, ops}, "command": "priority P1", "author": "owner"})

	for _, tb := range []struct{ name, order string }{{"tasks", "id"}, {"entries", "id"}, {"notifications", "id"}, {"task_links", "kind, src, dst"}} {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableStamps(out.String())
	gold := filepath.Join("testdata", "golden_bulk_rights_"+scenarioBackend+".txt")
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
		t.Fatalf("права пакета разошлись с эталоном (см. %s.got)", gold)
	}
}
