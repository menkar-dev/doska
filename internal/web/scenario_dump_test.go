package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Сценарий записи по REST и MCP с зафиксированными часами и сверка дампов с эталоном:
// запись в базу — после любого рефакторинга слоёв — должна остаться той же байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run TestScenarioDump (на SQLite и с -tags pg).

var reWallClock = regexp.MustCompile(`"updated_at":"[^"]*"`)

// reStatusID — номера статусов расходятся у SQLite и Postgres (порядок вставки и последовательности), в «any»-эталон не идут.
var reStatusID = regexp.MustCompile(`\{"id":\d+,"key"`)

var scenarioTables = []struct{ name, order string }{
	{"tasks", "id"},
	{"entries", "id"},
	{"notifications", "id"},
	{"sprint_burndown", "sprint_id, day"},
	{"flow_daily", "project, day, category"},
}

func dumpTable(t *testing.T, db *sql.DB, name, order string) string {
	t.Helper()
	// Номера статусов (status_id, workflow_statuses.id) — служебная связь: в дампе задачи статус показан ключом, как был
	// текстовый столбец, номер процесса не нужен; эталон хранит то, что пишет код.
	q := `SELECT * FROM ` + name + ` ORDER BY ` + order
	if name == "tasks" {
		q = `SELECT t.*, ws.key FROM tasks t JOIN workflow_statuses ws ON ws.id = t.status_id ORDER BY t.` + order
	}
	rows, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	all, _ := rows.Columns()
	if name == "tasks" {
		all = all[:len(all)-1]
	}
	var cols []string
	var keep []int
	for i, c := range all {
		switch {
		case c == "id" && name == "workflow_statuses":
		case c == "status_id" && name == "tasks":
		case c == "description" && name == "tasks":
			// Положение статуса в дампе — как у прежнего текстового столбца: порядок status_id в SQLite и Postgres разный.
			cols, keep = append(cols, c, "status"), append(keep, i, len(all))
		default:
			cols, keep = append(cols, c), append(keep, i)
		}
	}
	if name == "tasks" {
		all = append(all, "")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "== %s (%s)\n", name, strings.Join(cols, ", "))
	for rows.Next() {
		vals := make([]any, len(all))
		ptrs := make([]any, len(all))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(cols))
		for j, i := range keep {
			v := vals[i]
			if bs, ok := v.([]byte); ok {
				v = string(bs)
			}
			parts[j] = fmt.Sprintf("%v", v)
		}
		b.WriteString(strings.Join(parts, " | ") + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestScenarioDump(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return day }
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	var out strings.Builder
	rest := func(method, path string, body any, code int) []byte {
		t.Helper()
		raw := call(t, srv, method, path, body, code)
		fmt.Fprintf(&out, "-- %s %s\n%s\n", method, path, raw)
		return raw
	}
	var a, b, c service.TaskDTO
	json.Unmarshal(rest("POST", "/api/tasks", map[string]any{"title": "Первая", "project": "infra", "estimate": 3, "priority": 1, "tags": []string{"x"}, "create_labels": true, "author": "claude-dev"}, 201), &a)
	json.Unmarshal(rest("POST", "/api/tasks", map[string]any{"title": "Вторая", "project": "infra", "estimate": 2, "blocked_by": []int64{a.ID}, "author": "claude-dev"}, 201), &b)
	json.Unmarshal(rest("POST", "/api/tasks?short=1", map[string]any{"title": "Третья @claude-qa", "project": "infra", "estimate": 5, "author": "claude-dev"}, 201), &c)

	var sp1 struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(rest("POST", "/api/sprints", map[string]any{"name": "S1", "goal": "g", "start_date": "2026-12-01", "end_date": "2026-12-10", "author": "claude-dev"}, 201), &sp1)
	rest("POST", fmt.Sprintf("/api/sprints/%d/plan", sp1.ID), map[string]any{"author": "claude-dev"}, 400) // без задач
	rest("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"sprint": fmt.Sprint(sp1.ID), "author": "claude-dev"}, 200)
	rest("PATCH", fmt.Sprintf("/api/tasks/%d", c.ID), map[string]any{"sprint": fmt.Sprint(sp1.ID), "author": "claude-dev"}, 200)
	rest("POST", fmt.Sprintf("/api/sprints/%d/start", sp1.ID), map[string]any{"author": "claude-dev"}, 200)

	day = day.Add(24 * time.Hour)
	rest("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"status": "in_progress", "assignee": "claude-dev", "comment": "взял", "author": "claude-dev"}, 200)
	rest("PATCH", fmt.Sprintf("/api/tasks/%d?short=1", c.ID), map[string]any{"status": "in_progress", "estimate": 3, "author": "claude-dev"}, 200)
	rest("PATCH", fmt.Sprintf("/api/tasks/%d", c.ID), map[string]any{"status": "bogus", "author": "claude-dev"}, 400)
	rest("POST", fmt.Sprintf("/api/tasks/%d/comments", a.ID), map[string]any{"text": "готово, @claude-review", "author": "claude-dev"}, 201)
	rest("POST", fmt.Sprintf("/api/tasks/%d/links", b.ID), map[string]any{"type": "relates_to", "to": c.ID, "author": "claude-dev"}, 200)
	rest("POST", fmt.Sprintf("/api/tasks/%d/worklog", a.ID), map[string]any{"time": "1h 30m", "comment": "день", "author": "claude-dev"}, 201)
	rest("POST", fmt.Sprintf("/api/tasks/%d/watch", c.ID), map[string]any{"author": "claude-qa"}, 200)
	rest("POST", fmt.Sprintf("/api/tasks/%d/move", b.ID), map[string]any{"before": a.ID, "author": "claude-dev"}, 400)

	day = day.Add(24 * time.Hour)
	rest("POST", "/api/tasks/bulk", map[string]any{"ids": []int64{a.ID, b.ID}, "priority": "P2", "add_labels": []string{"x"}, "author": "claude-dev"}, 200)
	rest("POST", "/api/command", map[string]any{"ids": []int64{b.ID, c.ID}, "command": "assignee claude-qa", "author": "claude-dev"}, 200)
	rest("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"status": "done", "author": "claude-dev"}, 200)

	day = day.Add(24 * time.Hour)
	rest("POST", fmt.Sprintf("/api/sprints/%d/complete", sp1.ID), map[string]any{"move_to": "backlog", "author": "claude-dev"}, 200)

	mcp := func(name string, args map[string]any) {
		t.Helper()
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
		fmt.Fprintf(&out, "-- mcp %s err=%v\n%s\n", name, isErr, txt)
	}
	mcp("create_task", map[string]any{"title": "Через MCP", "project": "infra", "estimate": 1, "author": "claude-dev"})
	mcp("update_task", map[string]any{"id": b.ID, "status": "in_progress", "author": "claude-dev"})
	mcp("add_comment", map[string]any{"id": b.ID, "text": "из MCP", "author": "claude-dev"})
	mcp("link_tasks", map[string]any{"from": b.ID, "type": "blocked_by", "to": c.ID, "author": "claude-dev"})
	mcp("log_work", map[string]any{"id": b.ID, "time": "30m", "author": "claude-dev"})
	mcp("update_task", map[string]any{"id": b.ID, "status": "done", "author": "owner"}) // отказ: от имени владельца

	for _, tb := range scenarioTables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	tools := mcpCall(t, srv, "tools/list", map[string]any{})
	tl, _ := json.MarshalIndent(tools, "", " ")
	// updated_at процесса ставится настоящими часами, а не st.Now.
	meta := reStatusID.ReplaceAll(reWallClock.ReplaceAll(call(t, srv, "GET", "/api/meta", nil, 200), []byte(`"updated_at":"-"`)), []byte(`{"id":0,"key"`))

	for name, got := range map[string]string{
		"scenario": out.String(), "tools_list": string(tl), "meta": string(meta),
	} {
		backend := scenarioBackend
		if name != "scenario" {
			backend = "any"
		}
		path := filepath.Join("testdata", "golden_"+name+"_"+backend+".txt")
		if os.Getenv("UPDATE_GOLDEN") != "" {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != got {
			os.WriteFile(path+".got", []byte(got), 0o644)
			t.Fatalf("%s разошёлся с эталоном (см. %s.got)", name, path)
		}
	}
}
