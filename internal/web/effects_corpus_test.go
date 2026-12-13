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

// Побочные эффекты записи — журнал, упоминания, блокеры, наблюдатели, уведомления — и их откат при
// отказе. Сверка дампов entries, notifications, watchers и связей байт в байт, с номерами записей.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run TestEffectsCorpus (на SQLite и с -tags pg).
func TestEffectsCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// Часы шагают на минуту с каждым запросом: updated_at зависимых задач различим между шагами.
	st.Now = func() time.Time { return day }
	ctx := context.Background()

	free, err := st.CreateWorkflow(ctx, store.WorkflowInput{Name: "Free", Author: "test",
		Statuses: []workflow.WStatus{
			{Key: "open", Label: "Open", Color: "#868e96", Category: "backlog"},
			{Key: "work", Label: "Work", Color: "#3b5bdb", Category: "active"},
			{Key: "closed", Label: "Closed", Color: "#2b8a3e", Category: "done"},
		}})
	if err != nil {
		t.Fatal(err)
	}
	_ = free
	for _, k := range []string{"infra", "old", "mig", "dor"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := NewHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	var out strings.Builder
	type obj struct {
		ID int64 `json:"id"`
	}
	// do пишет запрос и ответ в эталон; отказ — тоже часть эталона.
	do := func(name, method, path string, body map[string]any) []byte {
		t.Helper()
		fmt.Fprintf(&out, "## %s\n", name)
		day = day.Add(time.Minute)
		if body != nil {
			if _, ok := body["author"]; !ok {
				body["author"] = "claude-dev"
			}
		}
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
		return raw
	}
	mcp := func(name, tool string, args map[string]any) {
		t.Helper()
		fmt.Fprintf(&out, "## mcp %s\n", name)
		day = day.Add(time.Minute)
		if _, ok := args["author"]; !ok {
			args["author"] = "claude-dev"
		}
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": tool, "arguments": args}))
		fmt.Fprintf(&out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
	}
	mk := func(name, project, title string, extra map[string]any) int64 {
		t.Helper()
		body := map[string]any{"title": title, "project": project}
		for k, v := range extra {
			body[k] = v
		}
		var o obj
		json.Unmarshal(do(name, "POST", "/api/tasks", body), &o)
		return o.ID
	}
	path := func(id int64) string { return fmt.Sprintf("/api/tasks/%d", id) }
	patch := func(name string, id int64, body map[string]any) { do(name, "PATCH", path(id), body) }

	// Имена, которых будят: адресат известен доске, если он исполнитель, автор записи или наблюдатель.
	mk("seed qa", "infra", "Исполнитель QA", map[string]any{"assignee": "claude-qa"})
	mk("seed review", "infra", "Исполнитель ревью", map[string]any{"assignee": "claude-review"})
	do("comment by known author", "POST", path(1)+"/comments", map[string]any{"text": "первая заметка", "author": "claude-ba"})

	// Создание: упоминания в описании, родитель, блокеры, исполнитель.
	epic := mk("create epic with mentions", "infra", "Эпик", map[string]any{"type": "epic",
		"description": "Смотрят @claude-qa и @claude-ba, не @ghost; автор @claude-dev; `@claude-review` в коде; почта a@b.c; @owner",
		"assignee":    "claude-qa"})
	a := mk("create blocker A", "infra", "Блокер A", map[string]any{"parent": epic})
	b := mk("create B blocked by A", "infra", "Блокируемая B", map[string]any{"blocked_by": []int64{a}, "assignee": "claude-review"})
	c := mk("create C blocked by A", "infra", "Блокируемая C", map[string]any{"blocked_by": []int64{a}, "assignee": "claude-qa"})
	d := mk("create D", "infra", "Блокер D", nil)
	do("link D blocks B", "POST", path(d)+"/links", map[string]any{"type": "blocks", "to": b})
	e := mk("create E in old project", "old", "Блокируемая E", map[string]any{"blocked_by": []int64{a}})
	f := mk("create F closed dependent", "infra", "Блокируемая F", map[string]any{"blocked_by": []int64{a}, "assignee": "claude-qa"})
	patch("close F", f, map[string]any{"status": "done"})
	oe := mk("create epic in old project", "old", "Эпик в old", map[string]any{"type": "epic"})
	oc := mk("create child of old epic", "infra", "Ребёнок эпика old", map[string]any{"parent": oe})
	if _, err := st.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}
	g := mk("create G assigned to service name", "infra", "Блокируемая G", map[string]any{"blocked_by": []int64{a}, "assignee": "api"})
	_ = g

	// Откат создания: событие и упоминание уже записаны, когда отказывает проверка типов или связь.
	story := mk("create plain parent", "infra", "Обычная", nil)
	sub := mk("create subtask", "infra", "Подзадача", map[string]any{"type": "subtask", "parent": story})
	mk("create under subtask refused", "infra", "Под подзадачей @claude-qa", map[string]any{"parent": sub, "type": "task", "description": "@claude-review"})
	mk("create with unknown blocker refused", "infra", "С неизвестным блокером", map[string]any{"description": "@claude-qa", "blocked_by": []int64{a, 99999}})
	mk("create under archived parent refused", "infra", "Под архивным", map[string]any{"description": "@claude-qa", "parent": e})

	// Правка: упоминание только нового, переход, комментарий с упоминанием, смена родителя.
	patch("description new mention", a, map[string]any{"description": "Теперь @claude-qa и @claude-review"})
	patch("description keeps old mention", a, map[string]any{"description": "Снова @claude-qa и @claude-review, плюс @claude-ba"})
	patch("transition and comment mention", a, map[string]any{"status": "in_progress", "comment": "Беру, @claude-review глянь", "title": "Блокер A (правка)"})
	patch("parent change", a, map[string]any{"parent": ""})
	patch("parent set again", a, map[string]any{"parent": fmt.Sprint(epic)})
	patch("comment only", a, map[string]any{"comment": "заметка @claude-qa", "author": "claude-ba"})
	patch("self mention", a, map[string]any{"comment": "сам себя @claude-dev"})

	// Откат правки: ошибка после записи событий — записей и уведомлений нет.
	patch("update with unknown parent refused", c, map[string]any{"description": "Новое @claude-review", "parent": "99999", "comment": "@claude-qa"})
	patch("update parent archived refused", c, map[string]any{"description": "Новое @claude-ba", "parent": fmt.Sprint(e), "comment": "@claude-qa"})
	patch("update remove archived parent refused", oc, map[string]any{"description": "Новое @claude-qa", "comment": "@claude-review", "parent": ""})
	patch("update epic cycle refused", epic, map[string]any{"title": "Эпик 2", "description": "@claude-review", "parent": fmt.Sprint(sub)})

	// Блокеры: закрытие одного из двух, последнего, переоткрытие, архивный и закрытый зависимые пропущены.
	patch("close A: B stays blocked, C unblocked", a, map[string]any{"status": "done"})
	patch("reopen A", a, map[string]any{"status": "in_progress"})
	patch("close A by assignee of C", a, map[string]any{"status": "done", "author": "claude-qa"})
	patch("cancel keeps closed", a, map[string]any{"status": "cancelled"})
	patch("reopen A to backlog", a, map[string]any{"status": "todo"})
	patch("close D", d, map[string]any{"status": "done"})
	patch("close A again: B unblocked", a, map[string]any{"status": "done"})
	patch("reopen D", d, map[string]any{"status": "todo"})
	do("unlink A blocks B", "DELETE", path(a)+"/links?type=blocks&to="+fmt.Sprint(b)+"&author=claude-dev", nil)
	do("unlink D blocks B", "DELETE", path(d)+"/links?type=blocks&to="+fmt.Sprint(b)+"&author=claude-dev", nil)

	// Закрытие блокера пакетом и командой.
	a2 := mk("create blocker A2", "infra", "Блокер A2", nil)
	h1 := mk("create H1", "infra", "Зависимая H1", map[string]any{"blocked_by": []int64{a2}, "assignee": "claude-review"})
	h2 := mk("create H2", "infra", "Зависимая H2", map[string]any{"blocked_by": []int64{a2, d}, "assignee": "claude-qa"})
	_, _ = h1, h2
	do("bulk close A2", "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{a2}, "status": "done"})
	do("bulk reopen A2", "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{a2}, "status": "todo"})
	do("command close A2 and D", "POST", "/api/command", map[string]any{"ids": []int64{a2, d}, "command": "state done"})
	do("command reopen A2", "POST", "/api/command", map[string]any{"ids": []int64{a2}, "command": "state todo"})

	// Смена процесса проекта закрывает блокер по соответствию статусов.
	m1 := mk("create blocker in mig", "mig", "Блокер в mig", nil)
	patch("mig blocker to work", m1, map[string]any{"status": "in_progress"})
	m2 := mk("create dependent of mig", "infra", "Зависимая от mig", map[string]any{"blocked_by": []int64{m1}, "assignee": "claude-review"})
	_ = m2
	do("project workflow move", "POST", "/api/projects/mig/workflow", map[string]any{"workflow_id": free.ID, "author": "claude-dev",
		"mapping": map[string]string{"todo": "open", "ready": "open", "in_progress": "closed", "review": "work", "qa": "work",
			"waiting_owner": "work", "waiting_device": "work", "done": "closed", "cancelled": "closed"}})

	// Комментарии и наблюдатели.
	cm := mk("create watched", "infra", "Наблюдаемая", map[string]any{"assignee": "claude-review"})
	do("watch by qa", "POST", path(cm)+"/watch", map[string]any{"author": "claude-qa"})
	do("watch by owner", "POST", path(cm)+"/watch", map[string]any{"author": "owner"})
	var c1 obj
	json.Unmarshal(do("comment with mentions", "POST", path(cm)+"/comments", map[string]any{"text": "см. @claude-ba и @owner, @ghost"}), &c1)
	do("comment by watcher", "POST", path(cm)+"/comments", map[string]any{"text": "ответ", "author": "claude-qa"})
	do("edit comment adds mention", "PATCH", fmt.Sprintf("/api/comments/%d", c1.ID), map[string]any{"text": "см. @claude-ba, @owner и @claude-review"})
	do("edit comment same text", "PATCH", fmt.Sprintf("/api/comments/%d", c1.ID), map[string]any{"text": "см. @claude-ba, @owner и @claude-review"})
	do("delete comment", "DELETE", fmt.Sprintf("/api/comments/%d?author=claude-dev", c1.ID), nil)
	do("transition by watched author", "PATCH", path(cm), map[string]any{"status": "in_progress", "author": "claude-qa"})
	do("unwatch qa", "POST", path(cm)+"/watch", map[string]any{"author": "claude-qa", "watch": false})
	patch("transition after unwatch", cm, map[string]any{"status": "done"})

	// DoR: события чек-листов и подтверждение предупреждений.
	do("dor checklist on", "PUT", "/api/projects/dor/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}})
	r1 := mk("create dor task", "dor", "DoR задача", map[string]any{"assignee": "claude-qa"})
	patch("dor add items", r1, map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"add": []map[string]any{{"text": "Спека", "required": true}, {"text": "Макет"}}}}})
	patch("dor warn without ack", r1, map[string]any{"status": "in_progress"})
	patch("dor warn with ack", r1, map[string]any{"status": "in_progress", "ack_warnings": true, "comment": "двигаю @claude-review"})

	// MCP: те же эффекты по другому каналу.
	mcp("create with mention", "create_task", map[string]any{"title": "MCP", "project": "infra", "description": "@claude-qa @claude-review", "blocked_by": []int64{d}})
	mcp("comment", "add_comment", map[string]any{"id": cm, "text": "из MCP @claude-ba"})
	mcp("close blocker", "update_task", map[string]any{"id": d, "status": "done"})
	mcp("reopen blocker", "update_task", map[string]any{"id": d, "status": "todo", "comment": "ошибка @claude-qa"})

	tables := []struct{ name, order string }{
		{"tasks", "id"}, {"entries", "id"}, {"notifications", "id"}, {"watchers", "task_id, who"},
		{"task_links", "kind, src, dst"}, {"entry_revisions", "id"},
	}
	for _, tb := range tables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableTickStamps(stableItemIDs(out.String()))
	gold := filepath.Join("testdata", "golden_effects_"+scenarioBackend+".txt")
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
		t.Fatalf("эффекты разошлись с эталоном (см. %s.got)", gold)
	}
}

var reStamp = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z`)

// stableStamps заменяет метки настоящего времени: since у наблюдателей ставит триггер базы, а не st.Now.
func stableStamps(s string) string {
	return reStamp.ReplaceAllStringFunc(s, func(m string) string {
		if m == "2026-12-01T10:00:00.000Z" {
			return m
		}
		return "<wall>"
	})
}

// stableTickStamps — как stableStamps, но метки шагающих часов корпуса (2026-12-01T10:xx) остаются.
func stableTickStamps(s string) string {
	return reStamp.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "2026-12-01T10:") {
			return m
		}
		return "<wall>"
	})
}
