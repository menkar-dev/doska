package main

import (
	"regexp"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// strictFlow — процесс с ограниченными переходами для тестов:
// new → doing → review → shipped, review → doing, new/doing → dropped.
func strictFlow() WorkflowInput {
	return WorkflowInput{
		Name: "Строгий",
		Statuses: []WStatus{
			{Key: "new", Label: "Новая", Category: "backlog"},
			{Key: "doing", Label: "Делаем", Category: "active"},
			{Key: "review", Label: "Ревью", Category: "waiting"},
			{Key: "shipped", Label: "Выкачено", Category: "done"},
			{Key: "dropped", Label: "Брошено", Category: "cancelled"},
		},
		Transitions: []Transition{
			{"new", "doing"}, {"doing", "review"}, {"review", "doing"}, {"review", "shipped"},
			{"new", "dropped"}, {"doing", "dropped"},
		},
		Author: "test",
	}
}

// flowStore — хранилище с проектом infra («Стандартный») и strict («Строгий»).
func flowStore(t *testing.T) (*Store, *Workflow) {
	t.Helper()
	s := newTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, strictFlow())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "strict", WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return s, wf
}

func flowServer(t *testing.T) (*httptest.Server, *Store, *Workflow) {
	t.Helper()
	s, wf := flowStore(t)
	h, err := newHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, s, wf
}

func inStrict(n *NewTask) { n.Project = "strict" }

func status(t *testing.T, s *Store, id int64) string {
	t.Helper()
	tk, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tk.Status
}

func logHas(t *testing.T, s *Store, id int64, sub string) bool {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range d.Log {
		if strings.Contains(e.Text, sub) {
			return true
		}
	}
	return false
}

// Переход разрешён и запрещён — на каждом пути: хранилище, REST, MCP,
// пакетная смена и перенос между проектами. Отказ перечисляет, куда можно.
func TestTransitionsOnEveryPath(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	id := mk(t, s, "строгая", inStrict)
	if st := status(t, s, id); st != "new" {
		t.Fatalf("новая задача в %q, ждали первый статус бэклога new", st)
	}

	// Хранилище.
	bad := "shipped"
	_, err := s.Update(ctx, id, Patch{Status: &bad, Author: "test"})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Делаем") || !strings.Contains(err.Error(), "Брошено") {
		t.Fatalf("new → shipped: %v", err)
	}

	// REST: отказ 400 с перечнем, разрешённый — 200.
	path := "/api/tasks/" + itoa(id)
	out := call(t, srv, "PATCH", path, map[string]any{"status": "shipped", "author": "test"}, 400)
	if !strings.Contains(string(out), "можно") || !strings.Contains(string(out), "Делаем") {
		t.Fatalf("REST отказ без перечня: %s", out)
	}
	call(t, srv, "PATCH", path, map[string]any{"status": "doing", "author": "test"}, 200)

	// MCP: doing → review можно, review → new — нет.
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
	other := mk(t, s, "вторая", inStrict)
	_, err = s.Bulk(ctx, []int64{id, other}, Patch{Status: &bad, Author: "test"}, "")
	var be *BulkError
	if !errors.As(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != other || !strings.Contains(be.Failures[0].Error, "Делаем") {
		t.Fatalf("bulk: %v", err)
	}
	if st := status(t, s, id); st != "review" {
		t.Fatalf("bulk откатился не весь: #%d в %q", id, st)
	}
	// REST bulk по категории: каждой — первый разрешённый статус категории.
	out = call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{other}, "category": "active", "author": "test"}, 200)
	if st := status(t, s, other); st != "doing" {
		t.Fatalf("bulk category=active: %q, %s", st, out)
	}

	// Перенос в проект с тем же ключом статуса — обычный переход, и он проверяется.
	wf2 := strictFlow()
	wf2.Name = "Строгий-2"
	w2, err := s.CreateWorkflow(ctx, wf2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "strict2", WorkflowID: w2.ID}); err != nil {
		t.Fatal(err)
	}
	p2, back := "strict2", "new"
	if _, err := s.Update(ctx, id, Patch{Project: &p2, Status: &back, Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("перенос со статусом review → new: %v", err)
	}
	if tk, _ := s.Get(ctx, id); tk.Project != "strict" {
		t.Fatalf("отказ переноса, а проект сменился: %+v", tk)
	}
	if _, err := s.Update(ctx, id, Patch{Project: &p2, Author: "test"}); err != nil {
		t.Fatalf("перенос с сохранением статуса: %v", err)
	}
}

// Перенос задачи в проект, в процессе которого нет её статуса: статус по
// категории (или явно указанный), событие в журнале.
func TestMoveTaskBetweenProjects(t *testing.T) {
	s, _ := flowStore(t)
	ctx := context.Background()
	id := mk(t, s, "из стандартного", func(n *NewTask) { n.Project = "infra" })
	setStatus(t, s, id, "waiting_owner")
	p := "strict"
	tk, err := s.Update(ctx, id, Patch{Project: &p, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Status != "review" || tk.Category != "waiting" {
		t.Fatalf("waiting_owner → %q (%s), ждали review по категории", tk.Status, tk.Category)
	}
	if !logHas(t, s, id, "перенос в проект с процессом «Строгий»") {
		t.Fatal("нет события о переносе")
	}
	// Обратно с явным статусом.
	p, st := "infra", "waiting_owner"
	if tk, err = s.Update(ctx, id, Patch{Project: &p, Status: &st, Author: "test"}); err != nil || tk.Status != "waiting_owner" {
		t.Fatalf("обратно: %v %+v", err, tk)
	}
	// В несуществующий проект — отказ со списком.
	p = "nope"
	if _, err := s.Update(ctx, id, Patch{Project: &p, Author: "test"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "strict") {
		t.Fatalf("в несуществующий проект: %v", err)
	}
}

// Удаление статуса с карточками: без mapping — отказ, с mapping — переезд с
// событием на каждой карточке. Слияние двух статусов — то же самое.
func TestDeleteStatusWithMappingAndMerge(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	a := mk(t, s, "a", inStrict)
	b := mk(t, s, "b", inStrict)
	setStatus(t, s, a, "doing")
	setStatus(t, s, b, "doing")
	setStatus(t, s, b, "review")

	// Убираем review без mapping — отказ, ничего не изменилось.
	in := strictFlow()
	in.Statuses = append(in.Statuses[:2:2], in.Statuses[3:]...)
	in.Transitions = []Transition{{"new", "doing"}, {"doing", "shipped"}, {"new", "dropped"}, {"doing", "dropped"}}
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if !errors.Is(err, ErrInvalid) || plan == nil || len(plan.Moves) != 1 || !plan.Moves[0].Required || plan.Moves[0].To != "doing" {
		t.Fatalf("без mapping: %v %+v", err, plan)
	}
	if st := status(t, s, b); st != "review" {
		t.Fatalf("отказ, а карточка уехала в %q", st)
	}
	// Предпросмотр не меняет ничего и считает карточки.
	in.DryRun, in.Mapping = true, map[string]string{"review": "doing"}
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Applied || plan.Moves[0].Count != 1 {
		t.Fatalf("dry_run: %v %+v", err, plan)
	}
	// Слияние review → doing.
	in.DryRun = false
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || !plan.Applied || plan.Moved != 1 {
		t.Fatalf("слияние: %v %+v", err, plan)
	}
	if st := status(t, s, b); st != "doing" {
		t.Fatalf("b в %q", st)
	}
	if !logHas(t, s, b, "Статус «Ревью» → «Делаем»: изменён процесс проекта") {
		t.Fatal("нет события о переезде")
	}
	if logHas(t, s, a, "изменён процесс проекта") {
		t.Fatal("событие на карточке, которая никуда не ехала")
	}
	w, _ := s.Workflow(ctx, wf.ID)
	if w.Status("review") != nil || !w.CanMove("doing", "shipped") {
		t.Fatalf("процесс после сохранения: %+v", w)
	}
	// Удаление статуса в закрытую категорию проставляет done_at.
	in.Statuses = []WStatus{in.Statuses[0], in.Statuses[2], in.Statuses[3]} // new, shipped, dropped
	in.Transitions = nil
	in.Mapping = map[string]string{"doing": "shipped"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, a); tk.Status != "shipped" || tk.DoneAt == "" {
		t.Fatalf("в shipped без done_at: %+v", tk)
	}
	audit, _ := s.Audit(ctx, 10)
	if len(audit) == 0 || !strings.Contains(audit[0].Text, "Процесс «Строгий»") || audit[0].Author != "test" {
		t.Fatalf("журнал настроек: %+v", audit)
	}
}

// Переименование статуса и процесса не трогает карточки.
func TestRenameKeepsCards(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	a := mk(t, s, "a", inStrict)
	setStatus(t, s, a, "doing")
	before, _ := s.Get(ctx, a)
	in := strictFlow()
	in.Name = "Строгий процесс"
	in.Statuses[1].Label = "В деле"
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || plan.Moved != 0 {
		t.Fatalf("%v %+v", err, plan)
	}
	after, _ := s.Get(ctx, a)
	if after.Status != "doing" || after.StatusLabel != "В деле" || after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("переименование тронуло карточку: %+v → %+v", before, after)
	}
	d, _ := s.Detail(ctx, a)
	if len(d.Log) != 2 { // создание и один переход
		t.Fatalf("лишние события: %+v", d.Log)
	}
}

// Смена процесса проекта: предпросмотр, отказ без mapping, применение с
// событием на каждой уехавшей карточке; и обратно.
func TestSwitchProjectWorkflow(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	std, _ := defaultWorkflowID(s.db)
	a := mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	setStatus(t, s, b, "done")

	in := ProjectWorkflowInput{WorkflowID: wf.ID, DryRun: true, Author: "test"}
	plan, err := s.SetProjectWorkflow(ctx, "infra", in)
	if err != nil || len(plan.Moves) != 2 {
		t.Fatalf("предпросмотр: %v %+v", err, plan)
	}
	mapping := map[string]string{}
	for _, m := range plan.Moves {
		mapping[m.From] = m.To
	}
	if mapping["todo"] != "new" || mapping["done"] != "shipped" {
		t.Fatalf("по категории: %v", mapping)
	}
	in.DryRun = false
	if _, err := s.SetProjectWorkflow(ctx, "infra", in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("без mapping: %v", err)
	}
	in.Mapping = mapping
	if plan, err = s.SetProjectWorkflow(ctx, "infra", in); err != nil || plan.Moved != 2 {
		t.Fatalf("применение: %v %+v", err, plan)
	}
	if status(t, s, a) != "new" || status(t, s, b) != "shipped" {
		t.Fatal("карточки не переехали")
	}
	if !logHas(t, s, b, "Статус «Готово» → «Выкачено»: изменён процесс проекта") {
		t.Fatal("нет события")
	}
	if p, _ := s.Project(ctx, "infra"); p.WorkflowID != wf.ID {
		t.Fatalf("процесс проекта: %+v", p)
	}
	// Обратно.
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: std, Author: "test",
		Mapping: map[string]string{"new": "todo", "shipped": "done"}}); err != nil {
		t.Fatal(err)
	}
	if status(t, s, a) != "todo" || status(t, s, b) != "done" {
		t.Fatal("обратно не переехали")
	}
}

// Ошибка посреди миграции откатывает всё: и карточки, и процесс.
func TestMigrationRollbackMidway(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	s, wf := flowStore(t)
	ctx := context.Background()
	a := mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	snaps := 0
	s.Snapshot = func(context.Context) error { snaps++; return nil }
	migrationHook = func(string) error { return errors.New("сбой посреди миграции") }
	t.Cleanup(func() { migrationHook = nil })

	_, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID, Mapping: map[string]string{"todo": "new"}})
	if err == nil || snaps != 1 {
		t.Fatalf("ждали ошибку после снимка: %v, снимков %d", err, snaps)
	}
	if p, _ := s.Project(ctx, "infra"); p.WorkflowID == wf.ID {
		t.Fatal("процесс проекта сменился, хотя миграция упала")
	}
	if status(t, s, a) != "todo" || logHas(t, s, a, "изменён процесс") {
		t.Fatal("карточка уехала, хотя миграция упала")
	}

	b := mk(t, s, "b", inStrict)
	setStatus(t, s, b, "doing")
	in := strictFlow()
	in.Statuses = append(in.Statuses[:1:1], in.Statuses[2:]...)
	in.Transitions = nil
	in.Mapping = map[string]string{"doing": "review"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err == nil {
		t.Fatal("ждали ошибку")
	}
	w, _ := s.Workflow(ctx, wf.ID)
	if w.Status("doing") == nil || status(t, s, b) != "doing" || len(w.Transitions) == 0 {
		t.Fatalf("процесс или карточка изменились: %+v, %s", w, status(t, s, b))
	}
	// Снимок не удался — миграция и не начиналась.
	migrationHook = nil
	s.Snapshot = func(context.Context) error { return errors.New("диск полон") }
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err == nil || !strings.Contains(err.Error(), "резервная копия") {
		t.Fatalf("без снимка: %v", err)
	}
	if status(t, s, b) != "doing" {
		t.Fatal("без снимка карточка уехала")
	}
}

// Логика по категориям на своём процессе: бэклог, доска, закрытие, блокеры,
// done_at, сводка.
func TestCategoryLogicOnCustomWorkflow(t *testing.T) {
	s, _ := flowStore(t)
	ctx := context.Background()
	blocker := mk(t, s, "блокер", inStrict, withPoints(3))
	waiting := mk(t, s, "ждёт", inStrict, func(n *NewTask) { n.BlockedBy = []int64{blocker} })

	backlog, _ := s.List(ctx, Filter{Backlog: true, Project: "strict"})
	if len(backlog) != 2 {
		t.Fatalf("бэклог по категории: %d", len(backlog))
	}
	setStatus(t, s, blocker, "doing")
	board, _ := s.List(ctx, Filter{Category: []string{"active", "waiting", "done"}, Project: "strict"})
	if len(board) != 1 || board[0].ID != blocker || board[0].Category != "active" {
		t.Fatalf("доска: %+v", board)
	}
	if b, _ := s.List(ctx, Filter{Blocked: true}); len(b) != 1 || b[0].ID != waiting {
		t.Fatalf("стоящие: %+v", b)
	}
	setStatus(t, s, blocker, "review")
	if b, _ := s.List(ctx, Filter{Category: []string{"waiting"}}); len(b) != 1 || b[0].ID != blocker {
		t.Fatalf("review — категория waiting, стоит и без блокера: %+v", b)
	}
	setStatus(t, s, blocker, "shipped")
	tk, _ := s.Get(ctx, blocker)
	if tk.DoneAt == "" || tk.Category != "done" {
		t.Fatalf("shipped без done_at: %+v", tk)
	}
	if w, _ := s.Get(ctx, waiting); len(w.OpenBlockers) != 0 {
		t.Fatalf("блокер в shipped (done) не разрешён: %+v", w.OpenBlockers)
	}
	if !logHas(t, s, waiting, "Unblocked: ") {
		t.Fatal("нет события о снятом блокере")
	}
	sum, _ := s.Summary(ctx, false)
	if sum.Open != 1 || sum.PointsByStatus["shipped"] != 3 {
		t.Fatalf("сводка: %+v", sum)
	}
	// Отменённое — тоже закрытое.
	st := "dropped"
	if tk, err := s.Update(ctx, waiting, Patch{Status: &st, Author: "test"}); err != nil || tk.DoneAt == "" {
		t.Fatalf("dropped: %v %+v", err, tk)
	}
}

// Метки: неизвестная отклоняется со списком, create_labels заводит;
// переименование, слияние и удаление — с событием на каждой карточке.
func TestLabelsLifecycle(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, NewTask{Title: "x", Tags: []string{"ui"}, Author: "test"}); err == nil {
		t.Fatal("неизвестная метка принята")
	}
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "ui", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	a := mk(t, s, "a", func(n *NewTask) { n.Tags = []string{"ui"} })
	b := mk(t, s, "b", func(n *NewTask) { n.Tags = []string{"frontend", "ui"}; n.CreateLabels = true })

	// MCP без create_labels — отказ со списком существующих.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task",
		"arguments": map[string]any{"title": "m", "tags": []string{"nope"}, "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "nope") || !strings.Contains(txt, "frontend") || !strings.Contains(txt, "create_labels") {
		t.Fatalf("MCP неизвестная метка: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_labels", "arguments": map[string]any{}}))
	if !strings.Contains(txt, `"usage": 2`) {
		t.Fatalf("list_labels: %s", txt)
	}

	// Переименование: ключ тот же, карточки не тронуты.
	name := "Интерфейс"
	if _, err := s.UpdateLabel(ctx, "ui", LabelInput{Name: &name, Author: "test"}); err != nil {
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
	if !logHas(t, s, b, "объединена с «Интерфейс»") {
		t.Fatal("нет события о слиянии")
	}

	// Удаление: без подтверждения числа — 409 с count, с ним — снимается.
	out := call(t, srv, "DELETE", "/api/labels/ui?author=test", nil, 409)
	if !strings.Contains(string(out), `"count":2`) {
		t.Fatalf("удаление без подтверждения: %s", out)
	}
	call(t, srv, "DELETE", "/api/labels/ui?confirm=2&author=test", nil, 200)
	for _, id := range []int64{a, b} {
		if tk, _ := s.Get(ctx, id); len(tk.Tags) != 0 || !logHas(t, s, id, "Метка «Интерфейс» удалена") {
			t.Fatalf("#%d после удаления: %v", id, tk.Tags)
		}
	}
}

// Архив проекта: подтверждение со списком открытых, только чтение (кроме
// комментариев), скрыт из списков и сводки, возврат восстанавливает всё.
func TestProjectArchive(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	a := mk(t, s, "открытая", inStrict, withPoints(5))
	other := mk(t, s, "чужая", func(n *NewTask) { n.Project = "infra" })
	setStatus(t, s, a, "doing")

	out := call(t, srv, "POST", "/api/projects/strict/archive", map[string]any{"author": "test"}, 409)
	var conf struct {
		Tasks []Ref `json:"tasks"`
		Count int   `json:"count"`
	}
	json.Unmarshal(out, &conf)
	if conf.Count != 1 || len(conf.Tasks) != 1 || conf.Tasks[0].ID != a {
		t.Fatalf("подтверждение: %s", out)
	}
	call(t, srv, "POST", "/api/projects/strict/archive", map[string]any{"author": "test", "confirm": true}, 200)
	if st := status(t, s, a); st != "doing" {
		t.Fatalf("архив сменил статус: %q", st)
	}

	// Новые — нельзя, перенос в него — нельзя, правка — нельзя, комментарий — можно.
	if _, err := s.Create(ctx, NewTask{Title: "в архив", Project: "strict", Author: "test"}); err == nil || !strings.Contains(err.Error(), "в архиве") {
		t.Fatalf("создание в архивном: %v", err)
	}
	p := "strict"
	if _, err := s.Update(ctx, other, Patch{Project: &p, Author: "test"}); err == nil || !strings.Contains(err.Error(), "в архиве") {
		t.Fatalf("перенос в архивный: %v", err)
	}
	title := "новое имя"
	if _, err := s.Update(ctx, a, Patch{Title: &title, Author: "test"}); err == nil || !strings.Contains(err.Error(), "только для чтения") {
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
	if !isErr || !strings.Contains(txt, "в архиве") {
		t.Fatalf("MCP запись в архивный: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment",
		"arguments": map[string]any{"id": a, "text": "из MCP", "author": "claude-test"}}))
	if isErr {
		t.Fatalf("MCP комментарий в архивный: %s", txt)
	}

	// Скрыт: списки, сводка, list_projects — пока не попросят.
	if l, _ := s.List(ctx, Filter{}); len(l) != 1 || l[0].ID != other {
		t.Fatalf("список без архивных: %+v", l)
	}
	if l, _ := s.List(ctx, Filter{ArchivedProject: true}); len(l) != 2 {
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
	if _, err := s.Update(ctx, a, Patch{Title: &title, Author: "test"}); err != nil {
		t.Fatalf("после возврата: %v", err)
	}
	if sum, _ := s.Summary(ctx, false); sum.Open != 2 {
		t.Fatalf("сводка после возврата: %+v", sum)
	}
	audit, _ := s.Audit(ctx, 10)
	var arch, unarch bool
	for _, e := range audit {
		arch = arch || strings.HasPrefix(e.Text, "Проект в архиве")
		unarch = unarch || strings.Contains(e.Text, "из архива")
	}
	if !arch || !unarch {
		t.Fatalf("журнал настроек: %+v", audit)
	}
}

// Удаление проекта: с задачами — только с числом задач и после снимка.
func TestDeleteProject(t *testing.T) {
	s, _ := flowStore(t)
	ctx := context.Background()
	mk(t, s, "a", inStrict)
	snaps := 0
	s.Snapshot = func(context.Context) error { snaps++; return nil }
	var ce *ConfirmError
	if err := s.DeleteProject(ctx, "strict", 0, "test"); !errors.As(err, &ce) || ce.Count != 1 {
		t.Fatalf("без подтверждения: %v", err)
	}
	if err := s.DeleteProject(ctx, "strict", 1, "test"); err != nil || snaps != 1 {
		t.Fatalf("удаление: %v, снимков %d", err, snaps)
	}
	if _, err := s.Project(ctx, "strict"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("проект остался: %v", err)
	}
}

// UI предлагает только разрешённые переходы: кнопки на странице задачи и
// цели перетаскивания на доске.
func TestUIOffersOnlyAllowed(t *testing.T) {
	srv, s, _ := flowServer(t)
	id := mk(t, s, "строгая", inStrict)
	setStatus(t, s, id, "doing")
	page := string(call(t, srv, "GET", "/browse/"+itoa(id), nil, 200))
	// Выбор статуса в панели полей (DOSKA-54): пункты лежат в строке поля State.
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
	// DOSKA-31: общая доска — колонки по статусам (процессы делят ключи), цвет у каждой.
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

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
