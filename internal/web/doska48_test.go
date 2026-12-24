package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func d48Server(t *testing.T, s *store.Store) *httptest.Server {
	t.Helper()
	h, err := newEnrollingHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	store.Must(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestPlanRESTAndMCP(t *testing.T) {
	s, cur, _, _ := store.D46Store(t)
	srv := d48Server(t, s)
	a := store.D46Task(t, s, "Первая", "backlog", nil)
	b := store.D46Task(t, s, "Вторая", "backlog", nil)
	ta, _ := s.Get(context.Background(), a)
	path := "/api/sprints/" + store.Itoa(cur.ID) + "/plan"
	out := call(t, srv, "POST", path, map[string]any{"add": []any{ta.Handle(), b}, "dry_run": true}, 200)
	var r store.PlanResult
	store.Must(t, json.Unmarshal(out, &r))
	if !r.DryRun || r.After.Tasks != cur.Tasks+2 {
		t.Fatalf("REST dry_run: %s", out)
	}
	out = call(t, srv, "POST", path, map[string]any{"add": []any{a, b}}, 200)
	r = store.PlanResult{}
	store.Must(t, json.Unmarshal(out, &r))
	if r.Count != 2 || r.DryRun {
		t.Fatalf("REST: %s", out)
	}
	out = call(t, srv, "POST", path, map[string]any{"remove": []any{a}}, 200)
	// Отказ: 400 и failures по задаче.
	out = call(t, srv, "POST", path, map[string]any{"remove": []any{a}}, 400)
	var e struct{ Failures []store.BulkFailure }
	store.Must(t, json.Unmarshal(out, &e))
	if len(e.Failures) != 1 || e.Failures[0].ID != a {
		t.Fatalf("failures: %s", out)
	}
	call(t, srv, "POST", path, map[string]any{}, 400)
	call(t, srv, "POST", "/api/sprints/999/plan", map[string]any{"add": []any{a}}, 404)

	// MCP отдаёт тот же JSON.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "plan_sprint", "arguments": map[string]any{
		"sprint": "current", "add": []any{a}, "dry_run": true, "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"dry_run": true`) || !strings.Contains(txt, `"after"`) || !strings.Contains(txt, `"velocity"`) {
		t.Fatalf("plan_sprint: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "plan_sprint", "arguments": map[string]any{
		"sprint": "next", "remove": []any{a}, "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "is not in") {
		t.Fatalf("plan_sprint отказ: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_sprint", "arguments": map[string]any{"sprint": "current"}}))
	if isErr || !strings.Contains(txt, `"velocity"`) {
		t.Fatalf("get_sprint: %s", txt)
	}
}

// без поля sprint задача идёт в общий Backlog (REST и MCP); спринт — только явным выбором, и тогда To Do.
func TestCreateDefaultsToBacklog(t *testing.T) {
	s, cur, _, _ := store.D46Store(t)
	srv := d48Server(t, s)
	var tk service.TaskDTO
	store.Must(t, json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Без спринта", "project": "doska"}, 201), &tk))
	if tk.SprintID != nil || tk.Category != "backlog" {
		t.Fatalf("REST: %+v", tk)
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"title": "Из MCP", "project": "doska", "author": "claude-test"}}))
	if isErr || strings.Contains(txt, `"sprint"`) || !strings.Contains(txt, `"status": "backlog"`) {
		t.Fatalf("MCP: %s", txt)
	}
	store.Must(t, json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "В спринт", "project": "doska", "sprint": "current"}, 201), &tk))
	if tk.SprintID == nil || *tk.SprintID != cur.ID || tk.Status != "ready" {
		t.Fatalf("явный спринт: %+v", tk)
	}
}
