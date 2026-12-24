package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func flowServer(t *testing.T) (*httptest.Server, *store.Store, *workflow.Workflow) {
	t.Helper()
	s, wf := store.FlowStore(t)
	h, err := newEnrollingHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, s, wf
}

// Переход разрешён и запрещён — на каждом пути: хранилище, REST, MCP,
// пакетная смена и перенос между проектами. Отказ перечисляет, куда можно.
func TestTransitionsOnEveryPath(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	id := store.Mk(t, s, "строгая", store.InStrict)
	if st := store.Status(t, s, id); st != "new" {
		t.Fatalf("новая задача в %q, ждали первый статус бэклога new", st)
	}

	// Хранилище.
	bad := "shipped"
	_, err := s.Update(ctx, id, store.Patch{Status: &bad, Author: "test"})
	if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "Делаем") || !strings.Contains(err.Error(), "Брошено") {
		t.Fatalf("new → shipped: %v", err)
	}

	// REST: отказ 400 с перечнем, разрешённый — 200.
	path := "/api/tasks/" + store.Itoa(id)
	out := call(t, srv, "PATCH", path, map[string]any{"status": "shipped", "author": "test"}, 400)
	if !strings.Contains(string(out), "allowed") || !strings.Contains(string(out), "Делаем") {
		t.Fatalf("REST отказ без перечня: %s", out)
	}
	call(t, srv, "PATCH", path, map[string]any{"status": "doing", "author": "test"}, 200)

	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task",
		"arguments": map[string]any{"id": id, "status": "review", "author": "claude-test"}}))
	if isErr {
		t.Fatalf("MCP doing → review: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task",
		"arguments": map[string]any{"id": id, "status": "new", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "Делаем") || !strings.Contains(txt, "Выкачено") {
		t.Fatalf("MCP review → new: %v %s", isErr, txt)
	}

	// Пакетная: review → shipped можно; у второй (new) — нельзя, и тогда ни одна.
	other := store.Mk(t, s, "вторая", store.InStrict)
	_, err = s.Bulk(ctx, []int64{id, other}, store.Patch{Status: &bad, Author: "test"}, "")
	var be *store.BulkError
	if !errors.As(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != other || !strings.Contains(be.Failures[0].Error, "Делаем") {
		t.Fatalf("bulk: %v", err)
	}
	if st := store.Status(t, s, id); st != "review" {
		t.Fatalf("bulk откатился не весь: #%d в %q", id, st)
	}
	// REST bulk по категории: каждой — первый разрешённый статус категории.
	out = call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{other}, "category": "active", "author": "test"}, 200)
	if st := store.Status(t, s, other); st != "doing" {
		t.Fatalf("bulk category=active: %q, %s", st, out)
	}

	// Перенос в проект с тем же ключом статуса — обычный переход, и он проверяется.
	wf2 := store.StrictFlow()
	wf2.Name = "Строгий-2"
	w2, err := s.CreateWorkflow(ctx, wf2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, store.ProjectInput{Key: "strict2", WorkflowID: w2.ID}); err != nil {
		t.Fatal(err)
	}
	p2, back := "strict2", "new"
	if _, err := s.Update(ctx, id, store.Patch{Project: &p2, Status: &back, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("перенос со статусом review → new: %v", err)
	}
	if tk, _ := s.Get(ctx, id); tk.Project != "strict" {
		t.Fatalf("отказ переноса, а проект сменился: %+v", tk)
	}
	if _, err := s.Update(ctx, id, store.Patch{Project: &p2, Author: "test"}); err != nil {
		t.Fatalf("перенос с сохранением статуса: %v", err)
	}
}

// Метки: неизвестная отклоняется со списком, create_labels заводит;
// переименование, слияние и удаление — с событием на каждой карточке.
func TestLabelsLifecycle(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, store.NewTask{Title: "x", Tags: []string{"ui"}, Author: "test"}); err == nil {
		t.Fatal("неизвестная метка принята")
	}
	if _, err := s.CreateLabel(ctx, store.LabelInput{Key: "ui", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	a := store.Mk(t, s, "a", func(n *store.NewTask) { n.Tags = []string{"ui"} })
	b := store.Mk(t, s, "b", func(n *store.NewTask) { n.Tags = []string{"frontend", "ui"}; n.CreateLabels = true })

	// MCP без create_labels — отказ со списком существующих.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task",
		"arguments": map[string]any{"title": "m", "tags": []string{"nope"}, "project": "infra", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "nope") || !strings.Contains(txt, "frontend") || !strings.Contains(txt, "create_labels") {
		t.Fatalf("MCP неизвестная метка: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_labels", "arguments": map[string]any{}}))
	if !strings.Contains(txt, `"usage": 2`) {
		t.Fatalf("list_labels: %s", txt)
	}

	// Переименование: ключ тот же, карточки не тронуты.
	name := "Интерфейс"
	if _, err := s.UpdateLabel(ctx, "ui", store.LabelInput{Name: &name, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, a); len(tk.Tags) != 1 || tk.Tags[0] != "ui" || tk.LabelInfo[0].Name != "Интерфейс" {
		t.Fatalf("после переименования: %+v", tk)
	}

	// Слияние frontend → ui: у b дубля нет, событие на карточке.
	if _, err := s.MergeLabel(ctx, "frontend", "ui", "test"); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, b); strings.Join(tk.Tags, ",") != "ui" {
		t.Fatalf("после слияния: %v", tk.Tags)
	}
	if !store.LogHas(t, s, b, "merged into «Интерфейс»") {
		t.Fatal("нет события о слиянии")
	}

	// Удаление: без подтверждения числа — 409 с count, с ним — снимается.
	out := call(t, srv, "DELETE", "/api/labels/ui?author=test", nil, 409)
	if !strings.Contains(string(out), `"count":2`) {
		t.Fatalf("удаление без подтверждения: %s", out)
	}
	call(t, srv, "DELETE", "/api/labels/ui?confirm=2&author=test", nil, 200)
	for _, id := range []int64{a, b} {
		if tk, _ := s.Get(ctx, id); len(tk.Tags) != 0 || !store.LogHas(t, s, id, "Label «Интерфейс» deleted") {
			t.Fatalf("#%d после удаления: %v", id, tk.Tags)
		}
	}
}

// Архив проекта: подтверждение со списком открытых, только чтение (кроме
// комментариев), скрыт из списков и сводки, возврат восстанавливает всё.
func TestProjectArchive(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	a := store.Mk(t, s, "открытая", store.InStrict, store.WithPoints(5))
	other := store.Mk(t, s, "чужая", func(n *store.NewTask) { n.Project = "infra" })
	store.SetStatus(t, s, a, "doing")

	out := call(t, srv, "POST", "/api/projects/strict/archive", map[string]any{"author": "test"}, 409)
	var conf struct {
		Tasks []store.Ref `json:"tasks"`
		Count int         `json:"count"`
	}
	json.Unmarshal(out, &conf)
	if conf.Count != 1 || len(conf.Tasks) != 1 || conf.Tasks[0].ID != a {
		t.Fatalf("подтверждение: %s", out)
	}
	call(t, srv, "POST", "/api/projects/strict/archive", map[string]any{"author": "test", "confirm": true}, 200)
	if st := store.Status(t, s, a); st != "doing" {
		t.Fatalf("архив сменил статус: %q", st)
	}

	// Новые — нельзя, перенос в него — нельзя, правка — нельзя, комментарий — можно.
	if _, err := s.Create(ctx, store.NewTask{Title: "в архив", Project: "strict", Author: "test"}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("создание в архивном: %v", err)
	}
	p := "strict"
	if _, err := s.Update(ctx, other, store.Patch{Project: &p, Author: "test"}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("перенос в архивный: %v", err)
	}
	title := "новое имя"
	if _, err := s.Update(ctx, a, store.Patch{Title: &title, Author: "test"}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("правка в архивном: %v", err)
	}
	if err := s.Link(ctx, a, "blocks", other, "test"); err == nil {
		t.Fatal("связь с задачей архивного проекта")
	}
	if _, err := s.Comment(ctx, a, "test", "всё ещё можно"); err != nil {
		t.Fatalf("комментарий в архивном: %v", err)
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task",
		"arguments": map[string]any{"id": a, "status": "review", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "archived") {
		t.Fatalf("MCP запись в архивный: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment",
		"arguments": map[string]any{"id": a, "text": "из MCP", "author": "claude-test"}}))
	if isErr {
		t.Fatalf("MCP комментарий в архивный: %s", txt)
	}

	// Скрыт: списки, сводка, list_projects — пока не попросят.
	if l, _ := s.List(ctx, store.Filter{}); len(l) != 1 || l[0].ID != other {
		t.Fatalf("список без архивных: %+v", l)
	}
	if l, _ := s.List(ctx, store.Filter{ArchivedProject: true}); len(l) != 2 {
		t.Fatalf("список с архивными: %d", len(l))
	}
	if sum, _ := s.Summary(ctx, false); sum.Open != 1 || sum.PointsByProject["strict"] != 0 {
		t.Fatalf("сводка без архивных: %+v", sum)
	}
	if sum, _ := s.Summary(ctx, true); sum.Open != 2 || sum.PointsByProject["strict"] != 5 {
		t.Fatalf("сводка с архивными: %+v", sum)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_projects", "arguments": map[string]any{}}))
	if strings.Contains(txt, `"strict"`) {
		t.Fatalf("list_projects показал архивный: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_projects", "arguments": map[string]any{"include_archived": true}}))
	if !strings.Contains(txt, `"archived": true`) {
		t.Fatalf("list_projects include_archived: %s", txt)
	}

	// Возврат.
	if _, err := s.UnarchiveProject(ctx, "strict", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, a, store.Patch{Title: &title, Author: "test"}); err != nil {
		t.Fatalf("после возврата: %v", err)
	}
	if sum, _ := s.Summary(ctx, false); sum.Open != 2 {
		t.Fatalf("сводка после возврата: %+v", sum)
	}
	audit, _ := s.Audit(ctx, 10)
	var arch, unarch bool
	for _, e := range audit {
		arch = arch || strings.HasPrefix(e.Text, "Project archived")
		unarch = unarch || strings.Contains(e.Text, "from the archive")
	}
	if !arch || !unarch {
		t.Fatalf("журнал настроек: %+v", audit)
	}
}

// UI предлагает только разрешённые переходы: кнопки на странице задачи и
// цели перетаскивания на доске.
func TestUIOffersOnlyAllowed(t *testing.T) {
	srv, s, _ := flowServer(t)
	id := store.Mk(t, s, "строгая", store.InStrict)
	store.SetStatus(t, s, id, "doing")
	page := string(call(t, srv, "GET", "/browse/"+store.Itoa(id), nil, 200))
	// Выбор статуса в панели полей: пункты лежат в строке поля State.
	page = page[strings.Index(page, `data-field="status"`):]
	page = page[:strings.Index(page, `data-field="priority"`)]
	if !strings.Contains(page, `data-value="review"`) || strings.Contains(page, `data-value="shipped"`) ||
		strings.Contains(page, `data-value="new"`) {
		t.Fatal("страница задачи предлагает лишние переходы")
	}
	board := string(call(t, srv, "GET", "/?project=strict", nil, 200))
	if !strings.Contains(board, `data-allowed="review dropped"`) || !strings.Contains(board, `data-drop-status="shipped"`) {
		t.Fatal("доска проекта: нет колонок процесса или разрешённых целей")
	}
	all := string(call(t, srv, "GET", "/", nil, 200))
	// общая доска — колонки по статусам (процессы делят ключи), цвет у каждой.
	if !strings.Contains(all, `data-drop-status="doing"`) || !strings.Contains(all, `data-drop-status="shipped"`) || strings.Contains(all, `data-drop-cat=`) {
		t.Fatal("общая доска: нет колонок по статусам")
	}
	colored := 0
	for _, col := range regexp.MustCompile(`<div class="col[^"]*"[^>]*>`).FindAllString(all, -1) {
		if strings.Contains(col, `style="--st:#`) {
			colored++
		}
	}
	if colored == 0 {
		t.Fatal("общая доска: колонки без цвета статуса")
	}
	call(t, srv, "GET", "/settings", nil, 200)
	call(t, srv, "GET", "/backlog?project=strict", nil, 200)
}
