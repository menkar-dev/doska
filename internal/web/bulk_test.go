package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func bulkServer(t *testing.T) (*httptest.Server, *store.Store, map[string]int64) {
	t.Helper()
	s, ids := jqlStore(t)
	h, err := newEnrollingHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, s, ids
}

func TestBulkEditFields(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	both := []int64{id["bug"], id["story"]}
	res, err := s.BulkEdit(ctx, store.BulkInput{IDs: both, Assignee: store.Ptr("claude-b"), Priority: "P1", Sprint: "Спринт 1",
		FixVersion: "1.0", AddLabels: []string{"api"}, RemoveLabels: []string{"ui"}, Comment: "пакетом", Author: "claude-a"})
	if err != nil || len(res.Tasks) != 2 {
		t.Fatalf("bulk: %v", err)
	}
	for _, x := range both {
		tk, _ := s.Get(ctx, x)
		if tk.Assignee != "claude-b" || tk.Priority != 1 || tk.SprintName != "Спринт 1" || tk.FixVersion != "1.0" ||
			strings.Join(tk.Tags, ",") != "api" {
			t.Fatalf("#%d: %+v", x, tk)
		}
		if !store.LogHas(t, s, x, "пакетом") {
			t.Fatalf("#%d: нет комментария", x)
		}
	}
	// Метки пакет сливает с текущими, а не заменяет набор.
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: both, AddLabels: []string{"ui"}, Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	for _, x := range both {
		if tk, _ := s.Get(ctx, x); strings.Join(tk.Tags, ",") != "api,ui" {
			t.Fatalf("#%d: метки %v, ожидалось api,ui", x, tk.Tags)
		}
	}
	// Снять: исполнителя — пустой строкой, спринт — backlog, релиз — none.
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: both, Assignee: store.Ptr(""), Sprint: "backlog", FixVersion: "none", Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	for _, x := range both {
		tk, _ := s.Get(ctx, x)
		if tk.Assignee != "" || tk.SprintID != nil || tk.FixVersionID != nil {
			t.Fatalf("#%d после снятия: %+v", x, tk)
		}
	}
}

func TestBulkEditAllOrNothing(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	// Релиз чужого проекта у одной — не меняется ни одна, и приоритет тоже (спринт общий, релизы — по проектам).
	_, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"], id["web"]}, Priority: "P3", FixVersion: "1.0", Author: "claude-a"})
	var be *store.BulkError
	if !errors.As(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != id["web"] {
		t.Fatalf("чужой спринт: %v", err)
	}
	if tk, _ := s.Get(ctx, id["bug"]); tk.Priority != 0 {
		t.Fatalf("откат не весь: %+v", tk)
	}
	// Несуществующая — отказ в перечне, а не 500.
	_, err = s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["story"], 9999}, Sprint: "Спринт 1", Author: "claude-a"})
	if !errors.As(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != 9999 {
		t.Fatalf("несуществующая: %v", err)
	}
	if tk, _ := s.Get(ctx, id["story"]); tk.SprintID != nil {
		t.Fatal("story попала в спринт при отказе пакета")
	}
	// Переход не по процессу — отказ (в процессе по умолчанию переходы свободны,
	// поэтому проверяем статус, которого в процессе нет).
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"]}, Status: "nope", Author: "claude-a"}); !errors.As(err, &be) {
		t.Fatalf("неизвестный статус: %v", err)
	}
	// Архивный проект — только чтение.
	store.Must(t, store.ErrOnly(s.ArchiveProject(ctx, "web", true, "test")))
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"], id["web"]}, Priority: "P2", Author: "claude-a"}); !errors.As(err, &be) || be.Failures[0].ID != id["web"] {
		t.Fatalf("архив: %v", err)
	}
	// Закрытый спринт — история: сделанную в нём задачу пакетом не вынуть.
	store.SetStatus(t, s, id["bug"], "done")
	sp, _ := s.ActiveSprint(ctx)
	if _, err := s.CompleteSprint(ctx, sp.ID, store.CompleteInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"]}, Sprint: "backlog", Author: "claude-a"}); !errors.As(err, &be) ||
		!strings.Contains(be.Failures[0].Error, "closed sprint") {
		t.Fatalf("закрытый спринт: %v", err)
	}
	// Метки: неизвестная — отказ до задач, с create_labels — заводится.
	var le *store.LabelsError
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"]}, AddLabels: []string{"новая"}, Author: "claude-a"}); !errors.As(err, &le) {
		t.Fatalf("неизвестная метка: %v", err)
	}
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"]}, AddLabels: []string{"новая"}, CreateLabels: true, Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	// Проверки входа.
	for name, in := range map[string]store.BulkInput{
		"пусто":            {IDs: []int64{id["bug"]}, Author: "a"},
		"нет задач":        {Priority: "P1", Author: "a"},
		"статус+категория": {IDs: []int64{id["bug"]}, Status: "done", Category: "done", Author: "a"},
		"метка туда-сюда":  {IDs: []int64{id["bug"]}, AddLabels: []string{"ui"}, RemoveLabels: []string{"UI"}, Author: "a"},
		"слишком много":    {IDs: make([]int64, store.BulkMax+1), Priority: "P1", Author: "a"},
		"плохой приоритет": {IDs: []int64{id["bug"]}, Priority: "P9", Author: "a"},
	} {
		if _, err := s.BulkEdit(ctx, in); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBulkOverRESTMCPAndUI(t *testing.T) {
	srv, s, id := bulkServer(t)
	ctx := context.Background()
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"INF-1", "INF-2"}, "priority": "P2", "add_labels": []string{"api"}, "author": "владелец"}, 200)
	for _, x := range []int64{id["bug"], id["story"]} {
		if tk, _ := s.Get(ctx, x); tk.Priority != 2 {
			t.Fatalf("REST #%d: %+v", x, tk)
		}
	}
	out := call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{id["bug"], "WEB-1"}, "fix_version": "1.0", "author": "владелец"}, 400)
	var e struct{ Failures []store.BulkFailure }
	json.Unmarshal(out, &e)
	if len(e.Failures) != 1 || e.Failures[0].ID != id["web"] {
		t.Fatalf("REST отказ: %s", out)
	}
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"NOPE-1"}, "priority": "P1", "author": "владелец"}, 404)
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id["web"]}, "category": "active", "author": "владелец"}, 200)

	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "bulk_update", "arguments": map[string]any{
		"ids": []any{"INF-1", id["story"]}, "assignee": "claude-c", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"count": 2`) {
		t.Fatalf("bulk_update: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "bulk_update", "arguments": map[string]any{
		"ids": []any{"INF-1", "WEB-1"}, "fix_version": "1.0", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "nothing changed") {
		t.Fatalf("bulk_update отказ: %s", txt)
	}
	if tk, _ := s.Get(ctx, id["bug"]); tk.FixVersionID != nil || tk.Assignee != "claude-c" {
		t.Fatalf("после отказа MCP: %+v", tk)
	}

	page := string(call(t, srv, "GET", "/backlog", nil, 200))
	if !strings.Contains(page, "data-bulk-fields") {
		t.Fatal("бэклог без массовой правки полей")
	}
	page = string(call(t, srv, "GET", "/search?jql="+url.QueryEscape("project = infra"), nil, 200))
	if !strings.Contains(page, "data-bulk-fields") || !strings.Contains(page, `class="pick"`) {
		t.Fatal("поиск без массовой правки")
	}
}

func TestBulkEditTypeEstimateParent(t *testing.T) {
	srv, s, id := bulkServer(t)
	ctx := context.Background()
	epic := store.Mk(t, s, "Эпик", func(n *store.NewTask) { n.Project = "infra"; n.Type = "epic" })
	both := []int64{id["bug"], id["story"]}
	// dry_run: проверено, не записано.
	res, err := s.BulkEdit(ctx, store.BulkInput{IDs: both, Type: "task", Estimate: store.PtrInt(5), Parent: store.FlexRef("INF-" + "0"), DryRun: true, Author: "claude-a"})
	if err == nil {
		t.Fatalf("parent INF-0 не существует: %+v", res)
	}
	ek, _ := s.Get(ctx, epic)
	res, err = s.BulkEdit(ctx, store.BulkInput{IDs: both, Type: "task", Estimate: store.PtrInt(5), Parent: store.FlexRef(ek.Handle()), DryRun: true, Author: "claude-a"})
	if err != nil || !res.DryRun || len(res.Tasks) != 2 {
		t.Fatalf("dry_run: %v", err)
	}
	for _, x := range both {
		if tk, _ := s.Get(ctx, x); tk.Type == "task" || tk.Parent != 0 {
			t.Fatalf("dry_run записал: %+v", tk)
		}
	}
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: both, Type: "task", Estimate: store.PtrInt(5), Parent: store.FlexRef(ek.Handle()), Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	for _, x := range both {
		tk, _ := s.Get(ctx, x)
		if tk.Type != "task" || *tk.Points != 5 || tk.Parent == 0 || tk.Parent != epic {
			t.Fatalf("#%d: %+v", x, tk)
		}
	}
	// Снятие: none и 0.
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: both, Estimate: store.PtrInt(0), Parent: "none", Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	for _, x := range both {
		if tk, _ := s.Get(ctx, x); tk.Points != nil || tk.Parent != 0 {
			t.Fatalf("#%d не снято: %+v", x, tk)
		}
	}
	// Оценка вне шкалы и неизвестный тип — отказ всего пакета.
	var be *store.BulkError
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: both, Estimate: store.PtrInt(4), Author: "claude-a"}); !errors.As(err, &be) || len(be.Failures) != 2 {
		t.Fatalf("оценка 4: %v", err)
	}
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: both, Type: "saga", Author: "claude-a"}); !errors.As(err, &be) {
		t.Fatalf("тип saga: %v", err)
	}
	// Запрещённая смена типа: эпик с родителем нельзя; у подзадачи нет детей; пакет откатывается целиком.
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: both, Parent: store.FlexRef(ek.Handle()), Author: "claude-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"], id["story"]}, Type: "epic", Priority: "P3", Author: "claude-a"}); !errors.As(err, &be) {
		t.Fatalf("эпик с родителем: %v", err)
	}
	if tk, _ := s.Get(ctx, id["bug"]); tk.Type == "epic" || tk.Priority == 3 {
		t.Fatalf("откат не весь: %+v", tk)
	}
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: []int64{epic}, Type: "subtask", Author: "claude-a"}); !errors.As(err, &be) {
		t.Fatalf("у подзадачи нет детей: %v", err)
	}
	if _, err = s.BulkEdit(ctx, store.BulkInput{IDs: []int64{epic}, Parent: store.FlexRef(ek.Handle()), Author: "claude-a"}); !errors.As(err, &be) {
		t.Fatalf("эпик сам себе родитель: %v", err)
	}
	// REST: parent числом и строкой, estimate числом, failures по задачам.
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"INF-1"}, "parent": epic, "estimate": 8, "type": "story", "author": "claude-a"}, 200)
	if tk, _ := s.Get(ctx, id["bug"]); tk.Type != "story" || *tk.Points != 8 || tk.Parent != epic {
		t.Fatalf("REST: %+v", tk)
	}
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"INF-1"}, "parent": "none", "author": "claude-a"}, 200)
	out := call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"INF-1", "INF-2"}, "estimate": 4, "author": "claude-a"}, 400)
	var fe struct{ Failures []store.BulkFailure }
	json.Unmarshal(out, &fe)
	if len(fe.Failures) != 2 {
		t.Fatalf("REST failures: %s", out)
	}
	// MCP.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "bulk_update", "arguments": map[string]any{
		"ids": []any{"INF-2"}, "type": "bug", "estimate": 2, "parent": ek.Handle(), "dry_run": true, "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"dry_run": true`) {
		t.Fatalf("MCP прогон: %s", txt)
	}
	if tk, _ := s.Get(ctx, id["story"]); tk.Type == "bug" || tk.Parent != epic {
		t.Fatalf("MCP прогон записал: %+v", tk)
	}
	if txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "bulk_update", "arguments": map[string]any{
		"ids": []any{"INF-2"}, "type": "bug", "estimate": 2, "parent": "none", "author": "claude-test"}})); isErr {
		t.Fatalf("MCP: %s", txt)
	}
	if tk, _ := s.Get(ctx, id["story"]); tk.Type != "bug" || *tk.Points != 2 || tk.Parent != 0 {
		t.Fatalf("MCP не записал: %+v", tk)
	}
}
