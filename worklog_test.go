package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]int{
		"1h 30m": 90, "1h30m": 90, "90m": 90, "1.5h": 90, "1,5": 90, "2": 120, "45 мин": 45,
		"2ч": 120, "1 час": 60, "3 часа": 180, "1d": 480, "1дн": 480, "1д 1ч": 540, "15min": 15,
	} {
		got, err := parseDuration(in)
		if err != nil || got != want {
			t.Errorf("%q → %d %v, ждали %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "1x", "0", "25h", "1h abc", "-1h"} {
		if _, err := parseDuration(bad); err == nil {
			t.Errorf("%q принято", bad)
		}
	}
}

func TestWorklogAndRemaining(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	s.now = func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local) }
	est := 8.0
	id := mk(t, s, "с оценкой", func(n *NewTask) { n.Project = "infra"; n.Hours = &est })
	if tk, _ := s.Get(ctx, id); tk.RemainingHours == nil || *tk.RemainingHours != 8 || tk.Spent != 0 {
		t.Fatalf("остаток от оценки: %+v", tk)
	}
	w, err := s.LogWork(ctx, id, LogWorkInput{Time: "1h 30m", Comment: "разбор", Author: "claude-test"})
	if err != nil || w.Minutes != 90 || w.Day != "2026-12-03" || w.Hours != 1.5 {
		t.Fatalf("списание: %v %+v", err, w)
	}
	tk, _ := s.Get(ctx, id)
	if tk.Spent != 1.5 || *tk.RemainingHours != 6.5 || tk.TimePct() != 18 {
		t.Fatalf("после списания: потрачено %v остаток %v", tk.Spent, *tk.RemainingHours)
	}
	if !logHas(t, s, id, "Списано 1 ч 30 мин; остаток 6 ч 30 мин: разбор") {
		t.Fatal("списание не в журнале")
	}
	if _, err := s.LogWork(ctx, id, LogWorkInput{Hours: 2, Day: "2026-12-01", Remaining: ptrF(1), Author: "claude-test"}); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, id); *tk.RemainingHours != 1 || tk.Spent != 3.5 {
		t.Fatalf("явный остаток: %+v", tk)
	}
	if _, err := s.LogWork(ctx, id, LogWorkInput{Time: "4h", Author: "claude-test"}); err != nil {
		t.Fatal(err)
	}
	tk, _ = s.Get(ctx, id)
	if *tk.RemainingHours != 0 || tk.Spent != 7.5 || tk.TimeOver() {
		t.Fatalf("остаток не уходит в минус: %+v", tk)
	}
	for name, in := range map[string]LogWorkInput{
		"будущий день":   {Time: "1h", Day: "2026-12-04"},
		"больше суток":   {Hours: 25},
		"и time и hours": {Time: "1h", Hours: 1},
		"ничего":         {},
		"плохая дата":    {Time: "1h", Day: "03.12.2026"},
		"минус остаток":  {Time: "1h", Remaining: ptrF(-2)},
	} {
		in.Author = "claude-test"
		if _, err := s.LogWork(ctx, id, in); err == nil {
			t.Errorf("%s: принято", name)
		}
	}
	// Удаление возвращает время в остаток.
	ws, _ := s.Worklogs(ctx, id)
	if len(ws) != 3 || ws[0].Day != "2026-12-03" || ws[2].Day != "2026-12-01" {
		t.Fatalf("журнал работ: %+v", ws)
	}
	// Запись в 4 ч упёрлась в ноль и уменьшила остаток только на 1 ч —
	// удаление возвращает ровно 1 ч, а не 4.
	must(t, s.DeleteWorklog(ctx, ws[0].ID, "владелец", true))
	if tk, _ := s.Get(ctx, id); *tk.RemainingHours != 1 || tk.Spent != 3.5 || !logHas(t, s, id, "Удалена запись журнала работ: 4 ч за 2026-12-03 (claude-test); остаток 1 ч") {
		t.Fatalf("удаление записи: %+v", tk)
	}
	// Остаток вручную и снятие: снова от оценки.
	if _, err := s.Update(ctx, id, Patch{Remaining: ptrF(2.5), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if !logHas(t, s, id, "Остаток, ч: 1 → 2.5") {
		t.Fatal("ручной остаток не в журнале")
	}
	var p Patch
	if err := json.Unmarshal([]byte(`{"remaining_hours":"","author":"test"}`), &p); err != nil {
		t.Fatal(err)
	}
	if tk, err := s.Update(ctx, id, p); err != nil || tk.ExplicitMin != nil || *tk.RemainingHours != 4.5 {
		t.Fatalf("снятие остатка: %v %+v", err, tk)
	}
	// Без оценки: остатка нет, потраченное копится.
	free := mk(t, s, "без оценки", func(n *NewTask) { n.Project = "infra" })
	must(t, errOnly(s.LogWork(ctx, free, LogWorkInput{Time: "30m", Author: "claude-test"})))
	if tk, _ := s.Get(ctx, free); tk.RemainingHours != nil || tk.Spent != 0.5 {
		t.Fatalf("без оценки: %+v", tk)
	}
	// Перерасход оценки виден.
	must(t, errOnly(s.LogWork(ctx, id, LogWorkInput{Time: "6h", Author: "claude-test"})))
	if tk, _ := s.Get(ctx, id); !tk.TimeOver() {
		t.Fatalf("перерасход: %+v", tk)
	}
	// Архивный проект: ни списать, ни удалить.
	ws, _ = s.Worklogs(ctx, id)
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWork(ctx, id, LogWorkInput{Time: "1h", Author: "claude-test"}); err == nil {
		t.Fatal("списание в архивном проекте")
	}
	if err := s.DeleteWorklog(ctx, ws[0].ID, "test", true); err == nil {
		t.Fatal("удаление записи в архивном проекте")
	}
}

func ptrF(v float64) *float64 { return &v }

func TestWorklogOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "estimate_hours": 4, "author": "владелец"}, 201)
	var w Worklog
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/INF-1/worklog", map[string]any{"time": "1h", "comment": "старт", "author": "владелец"}, 201), &w)
	if w.Minutes != 60 || w.Author != "владелец" {
		t.Fatalf("REST списание: %+v", w)
	}
	call(t, srv, "POST", "/api/tasks/INF-1/worklog", map[string]any{"time": "сколько-то", "author": "владелец"}, 400)

	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "log_work", "arguments": map[string]any{
		"id": "INF-1", "time": "30m", "comment": "тесты", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"spent_hours": 1.5`) || !strings.Contains(txt, `"remaining_hours": 2.5`) {
		t.Fatalf("log_work: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "log_work", "arguments": map[string]any{
		"id": 1, "hours": 1, "author": "владелец"}}))
	if !isErr {
		t.Fatalf("log_work от имени владельца: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": map[string]any{"id": "INF-1"}}))
	if isErr || !strings.Contains(txt, `"worklog": [`) || !strings.Contains(txt, `"comment": "тесты"`) {
		t.Fatalf("get_task с журналом работ: %s", txt)
	}
	var got struct{ Worklog []Worklog }
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/INF-1/worklog", nil, 200), &got)
	if len(got.Worklog) != 2 {
		t.Fatalf("GET worklog: %+v", got)
	}
	call(t, srv, "DELETE", "/api/worklog/"+itoa(got.Worklog[0].ID)+"?author=владелец", nil, 200)
	call(t, srv, "DELETE", "/api/worklog/99999?author=владелец", nil, 404)

	page := string(call(t, srv, "GET", "/t/INF-1", nil, 200))
	for _, want := range []string{"Учёт времени", `data-form="worklog"`, "потрачено 1 ч", "старт", `name="remaining_hours"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("страница задачи: нет %q", want)
		}
	}
	page = string(call(t, srv, "GET", "/backlog", nil, 200))
	if !strings.Contains(page, "⏲ 1/4 ч") {
		t.Fatal("бэклог: нет значка времени")
	}
}
