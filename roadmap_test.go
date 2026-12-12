package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartDateRules(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, NewTask{Title: "x", Start: "2026-13-01", Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("неверная дата начала: %v", err)
	}
	if _, err := s.Create(ctx, NewTask{Title: "x", Start: "2026-05-02", Due: "2026-05-01", Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("начало позже срока при создании: %v", err)
	}
	task, err := s.Create(ctx, NewTask{Title: "x", Start: "2026-05-01", Due: "2026-05-10", Author: "test"})
	must(t, err)
	if task.Start != "2026-05-01" {
		t.Fatalf("начало не сохранилось: %+v", task)
	}
	if _, err := s.Update(ctx, task.ID, Patch{Due: ptr("2026-04-30"), Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("срок раньше начала: %v", err)
	}
	up, err := s.Update(ctx, task.ID, Patch{Start: ptr("2026-05-03"), Author: "test"})
	must(t, err)
	if up.Start != "2026-05-03" || !strings.Contains(logText(t, s, task.ID), "Start date") {
		t.Fatalf("правка начала: %+v", up)
	}
	up, err = s.Update(ctx, task.ID, Patch{Start: ptr(""), Author: "test"})
	must(t, err)
	if up.Start != "" {
		t.Fatal("начало не снялось")
	}
	// Триггер страхует путь мимо кода.
	if _, err := s.db.Exec(`UPDATE tasks SET start_date = '2026-06-01' WHERE id = ?`, task.ID); err == nil {
		t.Fatal("начало позже срока мимо кода")
	}
	// JQL: start.
	s.Update(ctx, task.ID, Patch{Start: ptr("2026-05-02"), Author: "test"})
	if ids := searchIDs(t, s, `start >= "2026-05-01" AND start <= "2026-05-05" ORDER BY start`); len(ids) != 1 || ids[0] != task.ID {
		t.Fatalf("jql start: %v", ids)
	}
	if ids := searchIDs(t, s, `startDate is EMPTY`); len(ids) != 0 {
		t.Fatalf("jql start empty: %v", ids)
	}
}

func TestRoadmapDerivesDates(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.now = func() time.Time { return time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC) }
	epic := func(title string, opts ...func(*NewTask)) int64 {
		return mk(t, s, title, append([]func(*NewTask){func(n *NewTask) { n.Project = "infra"; n.Type = "epic" }}, opts...)...)
	}
	own := epic("свои даты", func(n *NewTask) { n.Start = "2026-05-01"; n.Due = "2026-05-15" })
	kids := epic("по подзадачам")
	for i, d := range [][2]string{{"2026-05-10", "2026-06-01"}, {"2026-05-05", "2026-06-20"}} {
		c := mk(t, s, "под", func(n *NewTask) { n.Project = "infra"; n.Parent = kids; n.Start = d[0]; n.Due = d[1] })
		if i == 0 {
			setStatus(t, s, c, "done")
		}
	}
	v := mkVersion(t, s, "infra", "1.0", "2026-07-01")
	byVer := epic("по версии", func(n *NewTask) { n.FixVersion = v.Name })
	open := epic("без срока")
	gone := epic("отменён")
	setStatus(t, s, gone, "cancelled")

	rm, err := s.Roadmap(ctx, "infra", false)
	must(t, err)
	got := map[int64]*RoadmapItem{}
	for _, it := range rm.Items {
		got[it.Epic.ID] = it
	}
	if _, ok := got[gone]; ok || len(rm.Items) != 4 {
		t.Fatalf("отменённый на роадмапе или не все: %d", len(rm.Items))
	}
	if it := got[own]; it.Start != "2026-05-01" || it.End != "2026-05-15" || it.StartFrom != "start_date" || it.EndFrom != "due" || !it.Overdue {
		t.Fatalf("свои даты: %+v", it)
	}
	if it := got[kids]; it.Start != "2026-05-05" || it.End != "2026-06-20" || it.StartFrom != "subtasks" || it.Children != 2 || it.Done != 1 || it.Pct != 50 {
		t.Fatalf("по подзадачам: %+v", it)
	}
	if it := got[byVer]; it.End != "2026-07-01" || it.EndFrom != "version" {
		t.Fatalf("по версии: %+v", it)
	}
	if it := got[open]; it.End != "" || it.EndFrom != "none" || it.StartFrom != "created" || !it.Open {
		t.Fatalf("без срока: %+v", it)
	}
	if rm.From > "2026-04-25" || rm.To < "2026-07-01" || rm.TodayX <= 0 || rm.TodayX >= 100 || len(rm.Ticks) < 2 {
		t.Fatalf("шкала: %s—%s today=%v ticks=%d", rm.From, rm.To, rm.TodayX, len(rm.Ticks))
	}
	if _, err := s.Roadmap(ctx, "nope", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("неизвестный проект: %v", err)
	}
}

func TestRoadmapOverHTTPAndMCP(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "<script>x</script>", "type": "epic", "project": "infra", "start_date": "2026-05-01", "due": "2026-05-30", "author": "test"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "y", "project": "infra", "start_date": "2026-05-09", "due": "2026-05-01", "author": "test"}, 400)
	out := string(call(t, srv, "GET", "/api/roadmap?project=infra", nil, 200))
	if !strings.Contains(out, `"start_from":"start_date"`) {
		t.Fatalf("REST: %s", out)
	}
	call(t, srv, "GET", "/api/roadmap", nil, 400)
	page := string(call(t, srv, "GET", "/roadmap?project=infra", nil, 200))
	if !strings.Contains(page, `<rect class="bar`) || strings.Contains(page, "<script>x") || !strings.Contains(page, "/static/keys.js") {
		t.Fatal("страница роадмапа: полоса, экранирование или клавиши")
	}
	call(t, srv, "GET", "/roadmap", nil, 200) // проект по умолчанию — первый
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_roadmap", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"end_from": "due"`) {
		t.Fatalf("get_roadmap: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{"id": 1, "start_date": "2026-05-02", "author": "claude-t", "verbose": true}}))
	if isErr || !strings.Contains(txt, "2026-05-02") {
		t.Fatalf("update_task start_date: %s", txt)
	}
	js := string(call(t, srv, "GET", "/static/keys.js", nil, 200))
	if !strings.Contains(js, "keydown") {
		t.Fatal("keys.js")
	}
}

func TestMigration18StartDate(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v17.db")
	db := migrateTo(t, path, 17)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v17 → v18: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v17-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
}
