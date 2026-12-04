package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func cmdErr(t *testing.T, s *Store, text string) *CommandError {
	t.Helper()
	_, err := s.ParseCommand(context.Background(), text, "claude-a")
	var ce *CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("%q: ждали CommandError, получили %v", text, err)
	}
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("%q: ошибка разбора не ErrInvalid", text)
	}
	return ce
}

func TestCommandGrammar(t *testing.T) {
	s, _ := jqlStore(t)
	ctx := context.Background()
	cases := []struct {
		text string
		chk  func(*BulkInput) bool
	}{
		{"state in progress", func(b *BulkInput) bool { return b.Status == "in_progress" }},
		{"STATE In Progress", func(b *BulkInput) bool { return b.Status == "in_progress" }},
		{"state done", func(b *BulkInput) bool { return b.Status == "done" }},
		{`state "In Progress"`, func(b *BulkInput) bool { return b.Status == "in_progress" }},
		{"for me", func(b *BulkInput) bool { return b.Assignee != nil && *b.Assignee == "claude-a" }},
		{"for claude-b", func(b *BulkInput) bool { return b.Assignee != nil && *b.Assignee == "claude-b" }},
		{"assignee none", func(b *BulkInput) bool { return b.Assignee != nil && *b.Assignee == "" }},
		{"assignee claude-a", func(b *BulkInput) bool { return b.Assignee != nil && *b.Assignee == "claude-a" }},
		{"priority P0", func(b *BulkInput) bool { return b.Priority == "P0" }},
		{"priority critical", func(b *BulkInput) bool { return b.Priority == "P0" }},
		{"priority Low", func(b *BulkInput) bool { return b.Priority == "P3" }},
		{"sprint current", func(b *BulkInput) bool { return b.Sprint == "active" }},
		{"sprint next", func(b *BulkInput) bool { return b.Sprint == "next" }},
		{"sprint backlog", func(b *BulkInput) bool { return b.Sprint == "backlog" }},
		{"sprint Спринт 1", func(b *BulkInput) bool { return b.Sprint == "Спринт 1" }},
		{"sprint 4", func(b *BulkInput) bool { return b.Sprint == "4" }},
		{"version 1.0", func(b *BulkInput) bool { return b.FixVersion == "1.0" }},
		{"version none", func(b *BulkInput) bool { return b.FixVersion == "none" }},
		{"tag UI tag #api untag old", func(b *BulkInput) bool {
			return strings.Join(b.AddLabels, ",") == "ui,api" && strings.Join(b.RemoveLabels, ",") == "old"
		}},
		{"sprint next state in progress priority P1 tag ui", func(b *BulkInput) bool {
			return b.Sprint == "next" && b.Status == "in_progress" && b.Priority == "P1" && len(b.AddLabels) == 1
		}},
		{"  state\tdone  ", func(b *BulkInput) bool { return b.Status == "done" }},
	}
	for _, c := range cases {
		pc, err := s.ParseCommand(ctx, c.text, "claude-a")
		if err != nil {
			t.Errorf("%q: %v", c.text, err)
			continue
		}
		if !c.chk(&pc.In) {
			t.Errorf("%q: разобрано как %+v", c.text, pc.In)
		}
	}
	pc, err := s.ParseCommand(ctx, "type bug estimate 3sp parent INF-1", "claude-a")
	if err != nil || len(pc.Steps) != 3 || pc.Steps[1].Value != "3" ||
		pc.In.Type != "bug" || pc.In.Estimate == nil || *pc.In.Estimate != 3 || pc.In.Parent != "INF-1" {
		t.Fatalf("type/estimate/parent: %+v %v", pc, err)
	}
	pc, err = s.ParseCommand(ctx, "estimate none parent none for none", "claude-a")
	if err != nil || *pc.In.Estimate != 0 || pc.In.Parent != "none" || pc.In.Assignee == nil || *pc.In.Assignee != "" {
		t.Fatalf("none: %+v %v", pc, err)
	}
	if pc, _ = s.ParseCommand(ctx, `for ""`, "claude-a"); pc == nil || *pc.In.Assignee != "" {
		t.Fatalf(`for "": %+v`, pc)
	}
	// «me» без автора — владелец.
	pc, _ = s.ParseCommand(ctx, "for me", "")
	if *pc.In.Assignee != owner {
		t.Errorf("me без автора: %q", *pc.In.Assignee)
	}
}

func TestCommandParseErrors(t *testing.T) {
	s, _ := jqlStore(t)
	cases := []struct {
		text   string
		offset int
		length int
		msg    string
		expect string // что-то из expected
	}{
		{"", 0, 0, "пустая команда", "state"},
		{"   ", 0, 0, "пустая команда", "sprint"},
		{"state", 5, 0, "нужно значение", "Бэклог"},
		{"state done sprint", 17, 0, "после «sprint»", "current"},
		{"foo bar", 0, 3, "неизвестное слово «foo»", "tag"},
		{"state done foo", 11, 3, "неизвестное слово «foo»", "untag"},
		{"state nowhere", 6, 7, "неизвестное значение «nowhere»", "Готово"},
		{"state in prog", 6, 2, "неизвестное значение «in»", "В работе"},
		{"priority P9", 9, 2, "неизвестное значение «P9»", "P0"},
		{"sprint Нету", 7, 4, "неизвестное значение", "next"},
		{"estimate 4", 9, 1, "неизвестное значение «4»", "5"},
		{"type epos", 5, 4, "неизвестное значение", "epic"},
		{"parent NOPE-9", 7, 6, "parent: нет задачи", ""},
		{"state done state backlog", 11, 5, "«state» уже задано", ""},
		{"for me assignee none", 7, 8, "«assignee» уже задано", ""},
		{"tag ui untag UI", 7, 8, "и добавляется, и снимается", ""},
		{"tag #", 4, 1, "пустая метка", ""},
		{"«state» done", 0, 7, "неизвестное слово", ""},
		{"state done 'quoted", 11, 7, "неизвестное слово", ""},
	}
	for _, c := range cases {
		ce := cmdErr(t, s, c.text)
		if ce.Offset != c.offset || ce.Length != c.length || !strings.Contains(ce.Message, c.msg) {
			t.Errorf("%q: offset=%d length=%d %q, ждали %d/%d %q", c.text, ce.Offset, ce.Length, ce.Message, c.offset, c.length, c.msg)
		}
		if c.expect != "" && !strings.Contains(strings.Join(ce.Expected, "|"), c.expect) {
			t.Errorf("%q: expected %v без %q", c.text, ce.Expected, c.expect)
		}
		if !strings.Contains(ce.Error(), "позиция") {
			t.Errorf("%q: текст ошибки без позиции: %s", c.text, ce)
		}
	}
	if _, err := s.ParseCommand(context.Background(), strings.Repeat("a", cmdMax+1), ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("длинная команда: %v", err)
	}
}

func TestCommandDryRunWritesNothing(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	before, _ := s.Get(ctx, id["web"])
	logBefore := logText(t, s, id["web"])
	res, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["web"]}, Command: "priority P3 for claude-z tag ui", Comment: "проба", Author: "claude-a", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.DryRun || res.Count != 1 || res.Tasks[0].Priority != 3 || len(res.Steps) != 3 {
		t.Fatalf("прогон: %+v", res.BulkResult)
	}
	after, _ := s.Get(ctx, id["web"])
	if after.Priority != before.Priority || after.Assignee != before.Assignee || strings.Join(after.Tags, ",") != strings.Join(before.Tags, ",") ||
		after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("прогон записал: %+v → %+v", before, after)
	}
	if logText(t, s, id["web"]) != logBefore {
		t.Fatal("прогон оставил запись в журнале")
	}
	// Тот же прогон без dry_run пишет.
	if _, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["web"]}, Command: "priority P3 for claude-z tag ui", Comment: "проба", Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	after, _ = s.Get(ctx, id["web"])
	if after.Priority != 3 || after.Assignee != "claude-z" || !logHas(t, s, id["web"], "проба") {
		t.Fatalf("команда не записала: %+v", after)
	}
}

func TestCommandAllOrNothing(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	// Релиз 1.0 есть только у infra: у задачи web отказ — не меняется и первая.
	_, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"], id["web"]}, Command: "priority P3 version 1.0", Author: "claude-a"})
	var be *BulkError
	if !errors.As(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != id["web"] {
		t.Fatalf("ждали отказ web: %v", err)
	}
	if tk, _ := s.Get(ctx, id["bug"]); tk.Priority != 0 || tk.FixVersionID != nil {
		t.Fatalf("первая задача изменена: %+v", tk)
	}
	// Новая метка без create_labels — отказ, с create_labels — заводится.
	if _, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "tag brandnew", Author: "claude-a"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("новая метка без create_labels: %v", err)
	}
	if _, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "tag brandnew", Author: "claude-a", CreateLabels: true}); err != nil {
		t.Fatal(err)
	}
	// Отказ задачи по оценке вне шкалы не оставляет половины правки.
	if _, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "priority P3 estimate 5 type nonsense", Author: "claude-a"}); err == nil {
		t.Fatal("неизвестный тип должен быть отказом разбора")
	}
	if tk, _ := s.Get(ctx, id["bug"]); tk.Priority != 0 {
		t.Fatalf("приоритет записан несмотря на отказ: %+v", tk)
	}
}

func TestCommandSprintBeforeState(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	if tk, _ := s.Get(ctx, id["web"]); tk.Category != "backlog" || tk.SprintID != nil {
		t.Fatalf("исходно web: %+v", tk)
	}
	res, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["web"]}, Command: "sprint current state in progress", Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, id["web"])
	if tk.Status != "in_progress" || tk.SprintName != "Спринт 1" || len(res.Sprints) == 0 {
		t.Fatalf("после «sprint current state in progress»: %+v", tk)
	}
	// Порядок слов не важен: статус и спринт идут одной правкой.
	if _, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["web"]}, Command: "state todo sprint backlog", Author: "claude-a"}); err != nil {
		t.Fatalf("обратный порядок: %v", err)
	}
}

func TestCommandOverRESTAndMCP(t *testing.T) {
	srv, s, id := bulkServer(t)
	ctx := context.Background()
	out := call(t, srv, "POST", "/api/command", map[string]any{"ids": []any{"INF-1", "INF-2"}, "command": "priority P3 tag api", "dry_run": true, "author": "владелец"}, 200)
	var ok struct {
		Count  int
		DryRun bool          `json:"dry_run"`
		Steps  []CommandStep `json:"steps"`
	}
	json.Unmarshal(out, &ok)
	if ok.Count != 2 || !ok.DryRun || len(ok.Steps) != 2 || ok.Steps[0].Field != "priority" {
		t.Fatalf("REST прогон: %s", out)
	}
	if tk, _ := s.Get(ctx, id["bug"]); tk.Priority != 0 {
		t.Fatal("REST прогон записал")
	}
	call(t, srv, "POST", "/api/command", map[string]any{"ids": []any{"INF-1"}, "command": "priority P3", "author": "владелец"}, 200)
	if tk, _ := s.Get(ctx, id["bug"]); tk.Priority != 3 {
		t.Fatalf("REST не записал: %+v", tk)
	}
	// Ошибка разбора: 400 и позиция.
	out = call(t, srv, "POST", "/api/command", map[string]any{"ids": []any{"INF-1"}, "command": "state nowhere", "author": "владелец"}, 400)
	var pe struct {
		Error    string
		Offset   *int
		Length   int
		Expected []string
	}
	json.Unmarshal(out, &pe)
	if pe.Offset == nil || *pe.Offset != 6 || pe.Length != 7 || len(pe.Expected) == 0 || !strings.Contains(pe.Error, "позиция 7") {
		t.Fatalf("REST ошибка разбора: %s", out)
	}
	// Отказ задачи — failures, как у bulk.
	out = call(t, srv, "POST", "/api/command", map[string]any{"ids": []any{"INF-1", "WEB-1"}, "command": "version 1.0", "author": "владелец"}, 400)
	var fe struct{ Failures []BulkFailure }
	json.Unmarshal(out, &fe)
	if len(fe.Failures) != 1 {
		t.Fatalf("REST отказ: %s", out)
	}
	call(t, srv, "POST", "/api/command", map[string]any{"ids": []any{"NOPE-1"}, "command": "priority P1", "author": "владелец"}, 404)
	call(t, srv, "POST", "/api/command", map[string]any{"ids": make([]int, bulkMax+1), "command": "priority P1", "author": "владелец"}, 400)

	// MCP.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "apply_command", "arguments": map[string]any{
		"ids": []any{"INF-2"}, "command": "for me priority P0", "dry_run": true, "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"dry_run": true`) || !strings.Contains(txt, `"steps"`) || !strings.Contains(txt, "claude-test") {
		t.Fatalf("apply_command прогон: %s", txt)
	}
	if tk, _ := s.Get(ctx, id["story"]); tk.Assignee != "claude-a" {
		t.Fatalf("MCP прогон записал: %+v", tk)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "apply_command", "arguments": map[string]any{
		"ids": []any{"INF-2"}, "command": "for me priority P0", "author": "claude-test"}}))
	if isErr {
		t.Fatalf("apply_command: %s", txt)
	}
	if tk, _ := s.Get(ctx, id["story"]); tk.Assignee != "claude-test" || tk.Priority != 0 {
		t.Fatalf("MCP не записал: %+v", tk)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "apply_command", "arguments": map[string]any{
		"ids": []any{"INF-2"}, "command": "state done sprint", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "позиция 18") {
		t.Fatalf("apply_command ошибка разбора: %s", txt)
	}
	_, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "apply_command", "arguments": map[string]any{
		"ids": []any{"INF-2"}, "command": "priority P1", "author": "владелец"}}))
	if !isErr {
		t.Fatal("apply_command от имени владельца должен отклоняться")
	}
}

func TestCommandTypeEstimateParent(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	epic := mk(t, s, "Эпик", func(n *NewTask) { n.Project = "infra"; n.Type = "epic" })
	ek, _ := s.Get(ctx, epic)
	// Пробный прогон — ничего не пишет.
	res, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "estimate 5 parent " + ek.Handle(), Author: "claude-a", DryRun: true})
	if err != nil || !res.DryRun {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, id["bug"]); *tk.Points != 3 || tk.Parent != 0 {
		t.Fatalf("прогон записал: %+v", tk)
	}
	// Родитель — по ключу напрямую, не из списка эпиков: годится и обычная история.
	if _, err = s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "type story estimate 13 parent " + ek.Handle(), Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, id["bug"])
	if tk.Type != "story" || *tk.Points != 13 || tk.Parent == 0 || tk.Parent != epic {
		t.Fatalf("не применилось: %+v", tk)
	}
	if _, err = s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "estimate none parent none for none", Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	tk, _ = s.Get(ctx, id["bug"])
	if tk.Points != nil || tk.Parent != 0 || tk.Assignee != "" {
		t.Fatalf("none не снял: %+v", tk)
	}
	// Родитель — любая задача по ключу, даже не эпик (не из LIMIT-списка подсказки).
	if _, err = s.ApplyCommand(ctx, CommandInput{IDs: []int64{id["bug"]}, Command: "parent INF-2", Author: "claude-a"}); err != nil {
		t.Fatalf("parent по ключу задачи: %v", err)
	}
	// Эпик без родителя: пакет отказывает и по команде.
	_, err = s.ApplyCommand(ctx, CommandInput{IDs: []int64{epic}, Command: "parent INF-1", Author: "claude-a"})
	var be *BulkError
	if !errors.As(err, &be) {
		t.Fatalf("эпик с родителем: %v", err)
	}
}
