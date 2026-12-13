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
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Правка и переходы по REST (PATCH) и MCP (update_task): каждый отказ корпуса и несколько удач;
// тексты, коды и дамп таблиц — байт в байт. Обновить эталон:
// UPDATE_GOLDEN=1 go test ./internal/web -run TestUpdateCorpus (на SQLite и с -tags pg).
func TestUpdateCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return day }
	ctx := context.Background()

	// Strict — граф Standard боевой доски: в тестовой базе Standard свободный, а переходы нужны.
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
	// kan — строгий процесс с тремя статусами, fre — свободный: на них проверяется переезд.
	kanban, err := st.CreateWorkflow(ctx, store.WorkflowInput{Name: "Kanban", Author: "test",
		Statuses: []workflow.WStatus{
			{Key: "new", Label: "New", Color: "#868e96", Category: "backlog"},
			{Key: "doing", Label: "Doing", Color: "#3b5bdb", Category: "active"},
			{Key: "finished", Label: "Finished", Color: "#2b8a3e", Category: "done"},
		},
		Transitions: []workflow.Transition{{From: "new", To: "doing"}, {From: "doing", To: "finished"}}})
	if err != nil {
		t.Fatal(err)
	}
	free, err := st.CreateWorkflow(ctx, store.WorkflowInput{Name: "Free", Author: "test",
		Statuses: []workflow.WStatus{
			{Key: "open", Label: "Open", Color: "#868e96", Category: "backlog"},
			{Key: "work", Label: "Work", Color: "#3b5bdb", Category: "active"},
			{Key: "closed", Label: "Closed", Color: "#2b8a3e", Category: "done"},
		}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.ProjectInput{
		{Key: "infra", WorkflowID: strict.ID}, {Key: "old"}, {Key: "dor", WorkflowID: strict.ID}, {Key: "dod", WorkflowID: strict.ID},
		{Key: "kan", WorkflowID: kanban.ID}, {Key: "fre", WorkflowID: free.ID}, {Key: "frd", WorkflowID: free.ID},
	} {
		p.Author = "test"
		if _, err := st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	h, err := NewHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	type obj struct {
		ID int64 `json:"id"`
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
	// setup — подготовка состояния: должна пройти, в эталон не пишется.
	setup := func(id int64, body map[string]any) {
		t.Helper()
		body["author"] = "claude-dev"
		call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), body, 200)
	}
	path := func(id int64) string { return fmt.Sprintf("/api/tasks/%d", id) }

	var out strings.Builder
	patch := func(name string, id int64, body map[string]any) {
		t.Helper()
		fmt.Fprintf(&out, "## %s\n", name)
		body["author"] = "claude-dev"
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("PATCH", srv.URL+path(id), bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(&out, "-- PATCH %s %d\n%s\n", path(id), resp.StatusCode, raw)
	}
	mcp := func(name string, args map[string]any) {
		t.Helper()
		fmt.Fprintf(&out, "## mcp %s\n", name)
		args["author"] = "claude-dev"
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": args}))
		fmt.Fprintf(&out, "-- mcp update_task err=%v\n%s\n", isErr, txt)
	}

	// Спринты: закрытый с одной сделанной задачей, идущий и запланированный.
	var closed, active, plan obj
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Closed", "start_date": "2026-12-01", "end_date": "2026-12-02", "author": "claude-dev"}, 201), &closed)
	inClosed := mk("infra", "Сделана в закрытом", map[string]any{"estimate": 3})
	setup(inClosed, map[string]any{"sprint": fmt.Sprint(closed.ID)})
	for _, s := range []string{"in_progress", "qa", "done"} {
		setup(inClosed, map[string]any{"status": s})
	}
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", closed.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", closed.ID), map[string]any{"move_to": "backlog", "author": "claude-dev"}, 200)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint A", "start_date": "2026-12-03", "end_date": "2026-12-09", "author": "claude-dev"}, 201), &active)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint P", "start_date": "2026-12-10", "end_date": "2026-12-16", "author": "claude-dev"}, 201), &plan)

	// Версии: открытая и выпущенная.
	var v1, v0 obj
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "claude-dev"}, 201), &v1)
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "0.9", "author": "claude-dev"}, 201), &v0)
	call(t, srv, "POST", fmt.Sprintf("/api/versions/%d/release", v0.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "POST", "/api/labels", map[string]any{"key": "known", "author": "claude-dev"}, 201)

	call(t, srv, "PUT", "/api/projects/dor/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	call(t, srv, "PUT", "/api/projects/dod/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "block"}, "cf_dor": map[string]any{"enabled": true, "mode": "warn"}}, 200)

	call(t, srv, "PUT", "/api/projects/frd/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}, "cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)

	a := mk("infra", "Основная", nil)
	b := mk("infra", "Вторая", map[string]any{"tags": []string{"known"}})
	epic := mk("infra", "Эпик", map[string]any{"type": "epic"})
	child := mk("infra", "Ребёнок", map[string]any{"parent": epic})
	inArchive := mk("old", "В архиве", nil)
	if _, err := st.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}

	// Поля: удачи и отказы.
	patch("ok title and fields", a, map[string]any{"title": "Основная 2", "description": "Описание @claude-qa", "priority": "P1", "assignee": "me", "refs": "ветка", "due": "2026-12-20", "start_date": "2026-12-05", "estimate": 5, "estimate_hours": 3, "remaining_hours": 2, "value": 4, "reason": "оценка агента"})
	patch("ok tags create labels", a, map[string]any{"tags": []string{"known", "fresh"}, "create_labels": true})
	patch("ok no change", a, map[string]any{"title": "Основная 2", "priority": "P1"})
	patch("ok comment only", a, map[string]any{"comment": "просто заметка"})
	patch("ok clear fields", a, map[string]any{"due": "", "start_date": "", "estimate": 0, "estimate_hours": 0, "remaining_hours": -1, "value": 0})
	patch("ok fix version", a, map[string]any{"fix_version": "1.0"})
	patch("ok clear fix version", a, map[string]any{"fix_version": "none"})
	patch("ok parent", child, map[string]any{"parent": ""})
	patch("ok parent set", child, map[string]any{"parent": fmt.Sprint(epic)})
	patch("empty title", a, map[string]any{"title": "  "})
	patch("long title", a, map[string]any{"title": strings.Repeat("я", 201)})
	patch("big description", a, map[string]any{"description": strings.Repeat("x", 65*1024)})
	patch("big refs", a, map[string]any{"refs": strings.Repeat("x", 65*1024)})
	patch("big comment", a, map[string]any{"comment": strings.Repeat("x", 65*1024)})
	patch("bad priority", a, map[string]any{"priority": "urgent"})
	patch("bad due", a, map[string]any{"due": "завтра"})
	patch("bad start", a, map[string]any{"start_date": "2026-13-01"})
	patch("start after due", a, map[string]any{"start_date": "2026-12-09", "due": "2026-12-01"})
	patch("bad estimate", a, map[string]any{"estimate": 4})
	patch("bad hours", a, map[string]any{"estimate_hours": 10001})
	patch("bad remaining", a, map[string]any{"remaining_hours": 10001})
	patch("value 6", a, map[string]any{"value": 6})
	patch("unknown type", a, map[string]any{"type": "saga"})
	patch("unknown label", a, map[string]any{"tags": []string{"nolabel"}})
	patch("unknown version", a, map[string]any{"fix_version": "9.9"})
	patch("released version", a, map[string]any{"fix_version": "0.9"})
	patch("unknown parent", a, map[string]any{"parent": "9999"})
	patch("parent cycle", epic, map[string]any{"parent": fmt.Sprint(child)})
	patch("epic gets parent", epic, map[string]any{"parent": fmt.Sprint(b)})
	patch("subtask with children", b, map[string]any{"type": "subtask", "parent": fmt.Sprint(a)})
	patch("stale", a, map[string]any{"title": "Устарело", "if_updated_at": "2020-01-01T00:00:00.000Z"})
	patch("fresh if_updated_at", a, map[string]any{"title": "Свежее", "if_updated_at": "2026-12-01T10:00:00.000Z"})
	patch("archived project task", inArchive, map[string]any{"title": "Новое имя"})
	patch("archived project comment only", inArchive, map[string]any{"comment": "ещё заметка"})
	patch("unknown checklist", a, map[string]any{"fields": map[string]any{"cf_nope": map[string]any{"check": []string{"x"}}}})
	patch("checklist off", a, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []map[string]any{{"text": "x"}}}}})
	patch("unknown field", a, map[string]any{"colour": "red"})

	// Переходы строгого процесса Standard.
	patch("transition refused", a, map[string]any{"status": "done"})
	patch("transition unknown status", a, map[string]any{"status": "nope"})
	patch("transition ok", a, map[string]any{"status": "ready"})
	patch("transition same status", a, map[string]any{"status": "ready"})
	patch("transition ok reason", a, map[string]any{"status": "in_progress", "comment": "начал", "reason": "по плану"})
	patch("transition refused from in_progress", a, map[string]any{"status": "done"})
	patch("transition and bad title", a, map[string]any{"status": "done", "title": ""})
	patch("transition refused and bad priority", a, map[string]any{"status": "done", "priority": "urgent"})
	dep := mk("infra", "Зависимая от основной", map[string]any{"blocked_by": []int64{a}})
	_ = dep
	patch("blockers closed", a, map[string]any{"status": "cancelled"})
	patch("reopen", a, map[string]any{"status": "todo"})

	// Спринт ⇔ статус.
	s1 := mk("infra", "Для спринта", nil)
	patch("sprint enter sets To Do", s1, map[string]any{"sprint": fmt.Sprint(plan.ID)})
	patch("sprint leave back to Backlog", s1, map[string]any{"sprint": "backlog"})
	patch("sprint closed refused", s1, map[string]any{"sprint": fmt.Sprint(closed.ID)})
	patch("sprint unknown", s1, map[string]any{"sprint": "999"})
	patch("sprint unknown and bad status", s1, map[string]any{"sprint": "999", "status": "nope"})
	patch("sprint no active", s1, map[string]any{"sprint": "active"})
	patch("sprint with explicit status", s1, map[string]any{"sprint": fmt.Sprint(plan.ID), "status": "in_progress"})
	patch("sprint leave from In Progress", s1, map[string]any{"sprint": "backlog"})
	patch("sprint move between", s1, map[string]any{"sprint": fmt.Sprint(plan.ID)})
	s2 := mk("infra", "Явный статус", nil)
	patch("sprint with same-step status", s2, map[string]any{"sprint": fmt.Sprint(plan.ID), "status": "ready"})
	patch("sprint with unreachable status", s2, map[string]any{"sprint": "backlog", "status": "done"})
	setup(s2, map[string]any{"sprint": "backlog"})
	patch("status Backlog into sprint", s2, map[string]any{"status": "ready"})
	patch("backlog status with sprint", s2, map[string]any{"sprint": fmt.Sprint(plan.ID), "status": "todo"})

	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", plan.ID), map[string]any{"author": "claude-dev"}, 200)
	patch("sprint active now", s2, map[string]any{"sprint": "active"})
	patch("sprint leave while in progress", s2, map[string]any{"status": "in_progress"})
	patch("sprint in active sprint, leave hint", s2, map[string]any{"sprint": "backlog"})
	patch("close and leave active sprint", s2, map[string]any{"status": "done", "sprint": "backlog"})
	patch("cancel and leave active sprint", s2, map[string]any{"status": "cancelled", "sprint": "backlog"})
	setup(s2, map[string]any{"status": "qa"})
	setup(s2, map[string]any{"status": "done"})
	patch("done stays in active sprint", s2, map[string]any{"sprint": "backlog"})
	patch("done moves to other sprint", s2, map[string]any{"sprint": fmt.Sprint(closed.ID)})

	// Закрытый спринт: история.
	patch("closed sprint move refused", inClosed, map[string]any{"sprint": fmt.Sprint(plan.ID)})
	patch("closed sprint estimate refused", inClosed, map[string]any{"estimate": 8})
	patch("closed sprint project move refused", inClosed, map[string]any{"project": "fre"})
	patch("closed sprint title ok", inClosed, map[string]any{"title": "Правка заголовка"})
	patch("closed sprint reopen detaches", inClosed, map[string]any{"status": "ready"})

	// Смена процесса проекта.
	m1 := mk("infra", "Переезд без статуса", nil)
	setup(m1, map[string]any{"status": "ready"})
	setup(m1, map[string]any{"status": "in_progress"})
	patch("move project maps status", m1, map[string]any{"project": "kan"})
	patch("move back maps status", m1, map[string]any{"project": "infra"})
	m2 := mk("infra", "Переезд с готовым", nil)
	for _, s := range []string{"ready", "in_progress", "qa"} {
		setup(m2, map[string]any{"status": s})
	}
	patch("move with step in new workflow", m2, map[string]any{"project": "kan", "status": "finished"})
	m3 := mk("infra", "Переезд в бэклог", nil)
	setup(m3, map[string]any{"status": "ready"})
	setup(m3, map[string]any{"status": "in_progress"})
	patch("move with unreachable step", m3, map[string]any{"project": "kan", "status": "new"})
	patch("move with unknown status", m3, map[string]any{"project": "kan", "status": "review"})
	patch("move to unknown project", m3, map[string]any{"project": "nope"})
	patch("move to archived project", m3, map[string]any{"project": "old"})
	m4 := mk("infra", "Бэклог в doing", nil)
	patch("move backlog to doing", m4, map[string]any{"project": "kan", "status": "doing"})
	m5 := mk("kan", "Из строгого в свободный", nil)
	setup(m5, map[string]any{"status": "doing"})
	setup(m5, map[string]any{"status": "finished"})
	patch("move out of strict workflow", m5, map[string]any{"project": "fre", "status": "work"})
	patch("move closed to free workflow", m5, map[string]any{"project": "fre"})
	patch("kanban transition refused", mk("kan", "Канбан", nil), map[string]any{"status": "finished"})
	m6 := mk("infra", "В спринте и переезд", map[string]any{"sprint": fmt.Sprint(plan.ID)})
	patch("move in sprint to backlog status", m6, map[string]any{"project": "kan", "status": "new"})
	patch("move in sprint keeps sprint", m6, map[string]any{"project": "kan"})
	patch("move with new workflow and bad title", m6, map[string]any{"project": "fre", "title": ""})

	// DoR и DoD: предупреждение, блок, ack, «отметить и перейти».
	d1 := mk("dor", "DoR задача", nil)
	patch("dor add items", d1, map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Спека", "required": true}, {"text": "Макет"}}}}})
	patch("dor warn without ack", d1, map[string]any{"status": "ready"})
	patch("dor warn with ack", d1, map[string]any{"status": "ready", "ack_warnings": true})
	d2 := mk("dor", "DoR в спринт", nil)
	patch("dor add item for sprint", d2, map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Критерии", "required": true}}}}})
	patch("dor sprint warn without ack", d2, map[string]any{"sprint": fmt.Sprint(plan.ID)})
	patch("dor sprint warn with ack", d2, map[string]any{"sprint": fmt.Sprint(plan.ID), "ack_warnings": true})
	d3 := mk("dor", "Отметить и перейти", nil)
	patch("dor add and move warns", d3, map[string]any{"status": "ready", "fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Один", "required": true}}}}})
	patch("dor add and move acked", d3, map[string]any{"status": "ready", "ack_warnings": true, "fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Один", "required": true}}}}})
	d4 := mk("dor", "Отметить и перейти", nil)
	patch("dor add one", d4, map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Один", "required": true}}}}})
	patch("dor check and move", d4, map[string]any{"status": "ready", "fields": map[string]any{"cf_dor": map[string]any{"check": []string{itemOf(t, srv, path(d4), "cf_dor")}}}})
	patch("dor warn and transition refused", mk("dor", "Два отказа", nil), map[string]any{"status": "done"})
	e1 := mk("dod", "DoD задача", nil)
	setup(e1, map[string]any{"status": "ready"})
	setup(e1, map[string]any{"status": "in_progress"})
	setup(e1, map[string]any{"status": "qa"})
	patch("dod add item", e1, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []map[string]any{{"text": "Тесты зелёные", "required": true}}}}})
	patch("dod block", e1, map[string]any{"status": "done"})
	patch("dod block ignores ack", e1, map[string]any{"status": "done", "ack_warnings": true})
	var dod struct {
		Fields map[string]struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"fields"`
	}
	json.Unmarshal(call(t, srv, "GET", path(e1), nil, 200), &dod)
	itemID := ""
	if f := dod.Fields["cf_dod"]; len(f.Items) > 0 {
		itemID = f.Items[0].ID
	}
	patch("dod check and close", e1, map[string]any{"status": "done", "fields": map[string]any{"cf_dod": map[string]any{"check": []string{itemID}}}})
	patch("dod unknown item", e1, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"check": []string{"nope"}}}})

	// Свободный процесс: из Backlog сразу в Done — оба списка применяются к одному переходу.
	g1 := mk("frd", "Оба списка", nil)
	patch("both add items", g1, map[string]any{"fields": map[string]any{
		"cf_dor": map[string]any{"add": []map[string]any{{"text": "Вход", "required": true}}},
		"cf_dod": map[string]any{"add": []map[string]any{{"text": "Выход", "required": true}}}}})
	patch("both warn without ack", g1, map[string]any{"status": "closed"})
	patch("both warn with ack", g1, map[string]any{"status": "closed", "ack_warnings": true})
	patch("both reopen", g1, map[string]any{"status": "open"})
	call(t, srv, "PUT", "/api/projects/frd/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "block"}}, 200)
	patch("both dod block", g1, map[string]any{"status": "closed", "ack_warnings": true})
	patch("both dor only", g1, map[string]any{"status": "work", "ack_warnings": true})

	// MCP: те же правила, ответ в виде текста инструмента.
	k1 := mk("infra", "MCP", nil)
	mcp("transition refused", map[string]any{"id": k1, "status": "done"})
	mcp("transition ok", map[string]any{"id": k1, "status": "ready", "comment": "взял"})
	mcp("unknown status", map[string]any{"id": k1, "status": "nope"})
	mcp("sprint and status in one call", map[string]any{"id": k1, "sprint": fmt.Sprint(plan.ID), "status": "in_progress"})
	mcp("sprint leave refused", map[string]any{"id": k1, "sprint": "backlog"})
	mcp("stale", map[string]any{"id": k1, "title": "x", "if_updated_at": "2020-01-01T00:00:00.000Z"})
	mcp("two errors", map[string]any{"id": k1, "title": "ok", "priority": "urgent", "due": "завтра"})
	mcp("project move without status", map[string]any{"id": k1, "project": "kan"})
	mcp("project move bad status", map[string]any{"id": k1, "project": "fre", "status": "review"})
	mcp("verbose", map[string]any{"id": k1, "title": "MCP 2", "verbose": true})
	mcp("dor warn", map[string]any{"id": d1, "status": "in_progress"})
	e2 := mk("dod", "MCP DoD", nil)
	for _, s := range []string{"ready", "in_progress", "qa"} {
		setup(e2, map[string]any{"status": s})
	}
	setup(e2, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []map[string]any{{"text": "Релиз", "required": true}}}}})
	mcp("dod block", map[string]any{"id": e2, "status": "done"})
	mcp("dod check and close", map[string]any{"id": e2, "status": "done", "check": map[string][]string{"cf_dod": {itemOf(t, srv, path(e2), "cf_dod")}}})
	k2 := mk("dor", "MCP DoR", nil)
	mcp("dor add", map[string]any{"id": k2, "checklist": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Спека", "required": true}}}}})
	mcp("dor warn without ack", map[string]any{"id": k2, "status": "ready"})
	mcp("dor warn with ack", map[string]any{"id": k2, "status": "ready", "ack_warnings": true})
	mcp("closed sprint reopen", map[string]any{"id": inClosed, "title": "Ещё раз"})
	mcp("archived project", map[string]any{"id": inArchive, "title": "Снова"})
	mcp("unknown task", map[string]any{"id": 9999, "title": "x"})
	mcp("parent set", map[string]any{"id": k1, "parent": fmt.Sprint(epic)})
	mcp("parent clear", map[string]any{"id": k1, "parent": "none"})

	tables := append([]struct{ name, order string }{}, scenarioTables...)
	tables = append(tables,
		struct{ name, order string }{"task_links", "kind, src, dst"},
		struct{ name, order string }{"task_tags", "task_id, tag"},
		struct{ name, order string }{"task_keys", "key"},
		struct{ name, order string }{"sprint_tasks", "sprint_id, task_id"})
	for _, tb := range tables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableItemIDs(out.String())
	gold := filepath.Join("testdata", "golden_update_"+scenarioBackend+".txt")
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
		t.Fatalf("правка разошлась с эталоном (см. %s.got)", gold)
	}
}

func strictGraph() []workflow.Transition {
	graph := map[string][]string{
		"todo":           {"ready", "waiting_owner", "cancelled"},
		"ready":          {"todo", "in_progress", "waiting_owner", "cancelled"},
		"in_progress":    {"ready", "review", "qa", "waiting_owner", "waiting_device", "cancelled"},
		"review":         {"ready", "qa", "waiting_owner"},
		"qa":             {"ready", "waiting_owner", "waiting_device", "done"},
		"waiting_owner":  {"todo", "ready", "in_progress", "review", "qa", "done", "cancelled"},
		"waiting_device": {"ready", "qa", "waiting_owner", "done", "cancelled"},
		"done":           {"todo", "ready"},
		"cancelled":      {"todo"},
	}
	order := []string{"todo", "ready", "in_progress", "review", "qa", "waiting_owner", "waiting_device", "done", "cancelled"}
	var out []workflow.Transition
	for _, from := range order {
		for _, to := range graph[from] {
			out = append(out, workflow.Transition{From: from, To: to})
		}
	}
	return out
}

// itemOf — номер первого пункта списка field у задачи.
func itemOf(t *testing.T, srv *httptest.Server, path, field string) string {
	t.Helper()
	var v struct {
		Fields map[string]struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"fields"`
	}
	json.Unmarshal(call(t, srv, "GET", path, nil, 200), &v)
	if f := v.Fields[field]; len(f.Items) > 0 {
		return f.Items[0].ID
	}
	return ""
}

var reItemID = regexp.MustCompile(`"id":\s?"[0-9a-f]{8}"`)

// stableItemIDs заменяет случайные номера пунктов списков порядковыми: в остальном вывод детерминирован.
func stableItemIDs(s string) string {
	seen := map[string]string{}
	return reItemID.ReplaceAllStringFunc(s, func(m string) string {
		id := m[strings.LastIndex(m, `"`)-8 : strings.LastIndex(m, `"`)] // pg печатает jsonb с пробелом после двоеточия
		if _, ok := seen[id]; !ok {
			seen[id] = fmt.Sprintf(`"id":"item%04d"`, len(seen)+1)
		}
		return seen[id]
	})
}
