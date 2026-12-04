package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func d48Server(t *testing.T, s *Store) *httptest.Server {
	t.Helper()
	h, err := newHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	must(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// rowsOf — число строк таблицы: пробный прогон не должен менять ни одну из них.
func asBulk(err error, be **BulkError) bool { return errors.As(err, be) }

func rowsOf(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	must(t, s.db.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&n))
	return n
}

func TestPlanDryRunWritesNothing(t *testing.T) {
	s, cur, _, _ := d46Store(t)
	ctx := context.Background()
	a := d46Task(t, s, "Первая", "backlog", nil)
	b := d46Task(t, s, "Вторая", "backlog", nil)
	var tables []string
	listTables := `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`
	if testBackendPG {
		listTables = `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`
	}
	rows, err := s.db.Query(listTables)
	must(t, err)
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		tables = append(tables, n)
	}
	rows.Close()
	snap := map[string]int{}
	for _, n := range tables {
		snap[n] = rowsOf(t, s, n)
	}
	res, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a, b}, DryRun: true, Author: "test"})
	must(t, err)
	if !res.DryRun || res.After.Points != cur.Points+6 || res.Sprint.Points != cur.Points || res.Count != 2 {
		t.Fatalf("итоги пробного прогона: %+v / %+v", res.Sprint, res.After)
	}
	for _, n := range tables {
		if got := rowsOf(t, s, n); got != snap[n] {
			t.Errorf("пробный прогон изменил %s: %d -> %d", n, snap[n], got)
		}
	}
	if tk, _ := s.Get(ctx, a); tk.SprintID != nil || tk.Category != "backlog" {
		t.Fatalf("задача изменилась: %+v", tk)
	}
}

func TestPlanAddRemoveAndAllOrNothing(t *testing.T) {
	s, cur, _, _ := d46Store(t)
	ctx := context.Background()
	a := d46Task(t, s, "Первая", "backlog", nil)
	b := d46Task(t, s, "Вторая", "backlog", nil)
	started := d46Task(t, s, "Начатая", "in_progress", cur)
	todo := d46Task(t, s, "Готовая к работе", "ready", cur)
	// Одна начатая в remove — не меняется ни одна, в failures именно она.
	_, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a}, Remove: []int64{started, todo}, Author: "test"})
	var be *BulkError
	if err == nil || !asBulk(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != started ||
		!strings.Contains(be.Failures[0].Error, "To Do first") {
		t.Fatalf("ждали отказ по начатой: %v", err)
	}
	if tk, _ := s.Get(ctx, a); tk.SprintID != nil {
		t.Fatal("a ушла в спринт при отказе пакета")
	}
	if tk, _ := s.Get(ctx, todo); tk.SprintID == nil {
		t.Fatal("todo вышла из спринта при отказе пакета")
	}
	// Задача не из этого спринта в remove — отказ.
	if _, err := s.Plan(ctx, cur.ID, PlanInput{Remove: []int64{b}, Author: "test"}); err == nil || !asBulk(err, &be) {
		t.Fatalf("ждали отказ: %v", err)
	}
	// Успех: добавить две, вынуть одну; статусы по правилу.
	res, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a, b}, Remove: []int64{todo}, Author: "test"})
	must(t, err)
	// +3 +3 за две добавленные и -3 за вынутую.
	if res.Count != 3 || res.After.Points != res.Sprint.Points+3 {
		t.Fatalf("итоги: до %+v, после %+v", res.Sprint, res.After)
	}
	ta, _ := s.Get(ctx, a)
	if ta.SprintID == nil || ta.Status != "ready" {
		t.Fatalf("a: %+v", ta)
	}
	tt, _ := s.Get(ctx, todo)
	if tt.SprintID != nil || tt.Category != "backlog" {
		t.Fatalf("todo: %+v", tt)
	}
	if _, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a}, Remove: []int64{a}, Author: "test"}); err == nil {
		t.Fatal("add и remove одной задачи — отказ")
	}
	// if_updated_at: устаревшее значение даёт 409-отказ задачи.
	if _, err := s.Plan(ctx, cur.ID, PlanInput{Remove: []int64{a}, Author: "test",
		IfUpdatedAt: map[string]string{itoa(a): "2000-01-01T00:00:00Z"}}); err == nil {
		t.Fatal("устаревший if_updated_at должен отказать")
	}
}

func TestPlanRESTAndMCP(t *testing.T) {
	s, cur, _, _ := d46Store(t)
	srv := d48Server(t, s)
	a := d46Task(t, s, "Первая", "backlog", nil)
	b := d46Task(t, s, "Вторая", "backlog", nil)
	ta, _ := s.Get(context.Background(), a)
	path := "/api/sprints/" + itoa(cur.ID) + "/plan"
	out := call(t, srv, "POST", path, map[string]any{"add": []any{ta.Handle(), b}, "dry_run": true}, 200)
	var r PlanResult
	must(t, json.Unmarshal(out, &r))
	if !r.DryRun || r.After.Tasks != cur.Tasks+2 {
		t.Fatalf("REST dry_run: %s", out)
	}
	out = call(t, srv, "POST", path, map[string]any{"add": []any{a, b}}, 200)
	r = PlanResult{}
	must(t, json.Unmarshal(out, &r))
	if r.Count != 2 || r.DryRun {
		t.Fatalf("REST: %s", out)
	}
	out = call(t, srv, "POST", path, map[string]any{"remove": []any{a}}, 200)
	// Отказ: 400 и failures по задаче.
	out = call(t, srv, "POST", path, map[string]any{"remove": []any{a}}, 400)
	var e struct{ Failures []BulkFailure }
	must(t, json.Unmarshal(out, &e))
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

// DOSKA-61: без поля sprint задача идёт в общий Backlog (REST и MCP); спринт — только явным выбором, и тогда To Do.
func TestCreateDefaultsToBacklog(t *testing.T) {
	s, cur, _, _ := d46Store(t)
	srv := d48Server(t, s)
	var tk Task
	must(t, json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Без спринта", "project": "doska"}, 201), &tk))
	if tk.SprintID != nil || tk.Category != "backlog" {
		t.Fatalf("REST: %+v", tk)
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"title": "Из MCP", "project": "doska", "author": "claude-test"}}))
	if isErr || strings.Contains(txt, `"sprint"`) || !strings.Contains(txt, `"status": "backlog"`) {
		t.Fatalf("MCP: %s", txt)
	}
	must(t, json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "В спринт", "project": "doska", "sprint": "current"}, 201), &tk))
	if tk.SprintID == nil || *tk.SprintID != cur.ID || tk.Status != "ready" {
		t.Fatalf("явный спринт: %+v", tk)
	}
}
