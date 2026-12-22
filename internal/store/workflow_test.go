package store

import (
	"context"
	"errors"
	"github.com/menkar-dev/doska/internal/issue"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Перенос задачи в проект, в процессе которого нет её статуса: статус по
// категории (или явно указанный), событие в журнале.
func TestMoveTaskBetweenProjects(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	id := Mk(t, s, "из стандартного", func(n *NewTask) { n.Project = "infra" })
	SetStatus(t, s, id, "waiting_owner")
	p := "strict"
	tk, err := s.Update(ctx, id, Patch{Project: &p, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Status != "review" || tk.Category != "waiting" {
		t.Fatalf("waiting_owner → %q (%s), ждали review по категории", tk.Status, tk.Category)
	}
	if !LogHas(t, s, id, "moved to a project with workflow «Строгий»") {
		t.Fatal("нет события о переносе")
	}
	// Обратно с явным статусом.
	p, st := "infra", "waiting_owner"
	if tk, err = s.Update(ctx, id, Patch{Project: &p, Status: &st, Author: "test"}); err != nil || tk.Status != "waiting_owner" {
		t.Fatalf("обратно: %v %+v", err, tk)
	}
	// В несуществующий проект — отказ со списком.
	p = "nope"
	if _, err := s.Update(ctx, id, Patch{Project: &p, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "strict") {
		t.Fatalf("в несуществующий проект: %v", err)
	}
}

// Удаление статуса с карточками: без mapping — отказ, с mapping — переезд с
// событием на каждой карточке. Слияние двух статусов — то же самое.
func TestDeleteStatusWithMappingAndMerge(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	b := Mk(t, s, "b", InStrict)
	SetStatus(t, s, a, "doing")
	SetStatus(t, s, b, "doing")
	SetStatus(t, s, b, "review")

	// Убираем review без mapping — отказ, ничего не изменилось.
	in := StrictFlow()
	in.Statuses = append(in.Statuses[:2:2], in.Statuses[3:]...)
	in.Transitions = []workflow.Transition{{From: "new", To: "doing"}, {From: "doing", To: "shipped"}, {From: "new", To: "dropped"}, {From: "doing", To: "dropped"}}
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if !errors.Is(err, i18n.ErrConflict) || plan == nil || len(plan.Moves) != 1 || !plan.Moves[0].Required || plan.Moves[0].To != "doing" {
		t.Fatalf("без mapping: %v %+v", err, plan)
	}
	if st := Status(t, s, b); st != "review" {
		t.Fatalf("отказ, а карточка уехала в %q", st)
	}
	// Предпросмотр не меняет ничего и считает карточки.
	in.DryRun, in.Mapping = true, map[string]string{"review": "doing"}
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Applied || plan.Moves[0].Count != 1 {
		t.Fatalf("dry_run: %v %+v", err, plan)
	}
	in.DryRun = false
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || !plan.Applied || plan.Moved != 1 {
		t.Fatalf("слияние: %v %+v", err, plan)
	}
	if st := Status(t, s, b); st != "doing" {
		t.Fatalf("b в %q", st)
	}
	if !LogHas(t, s, b, "Status «Ревью» → «Делаем»: project workflow edited") {
		t.Fatal("нет события о переезде")
	}
	if LogHas(t, s, a, "изменён процесс проекта") {
		t.Fatal("событие на карточке, которая никуда не ехала")
	}
	w, _ := issue.LoadWorkflow(context.Background(), s.WorkflowRepo(), wf.ID)
	if w.Status("review") != nil || !w.CanMove("doing", "shipped") {
		t.Fatalf("процесс после сохранения: %+v", w)
	}
	// Удаление статуса в закрытую категорию проставляет done_at.
	in.Statuses = []workflow.WStatus{in.Statuses[0], in.Statuses[2], in.Statuses[3]} // new, shipped, dropped
	in.Transitions = nil
	in.Mapping = map[string]string{"doing": "shipped"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, a); tk.Status != "shipped" || tk.DoneAt == "" {
		t.Fatalf("в shipped без done_at: %+v", tk)
	}
	audit, _ := s.Audit(ctx, 10)
	if len(audit) == 0 || !strings.Contains(audit[0].Text, "Workflow «Строгий»") || audit[0].Author != "test" {
		t.Fatalf("журнал настроек: %+v", audit)
	}
}

// Переименование статуса и процесса не трогает карточки.
func TestRenameKeepsCards(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	SetStatus(t, s, a, "doing")
	before, _ := s.Get(ctx, a)
	in := StrictFlow()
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
	s, wf := FlowStore(t)
	ctx := context.Background()
	std, _ := s.WorkflowRepo().DefaultWorkflowID(context.Background())
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := Mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	SetStatus(t, s, b, "done")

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
	if _, err := s.SetProjectWorkflow(ctx, "infra", in); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("без mapping: %v", err)
	}
	in.Mapping = mapping
	if plan, err = s.SetProjectWorkflow(ctx, "infra", in); err != nil || plan.Moved != 2 {
		t.Fatalf("применение: %v %+v", err, plan)
	}
	if Status(t, s, a) != "new" || Status(t, s, b) != "shipped" {
		t.Fatal("карточки не переехали")
	}
	if !LogHas(t, s, b, "Status «Done» → «Выкачено»: project workflow changed") {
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
	if Status(t, s, a) != "todo" || Status(t, s, b) != "done" {
		t.Fatal("обратно не переехали")
	}
}

// Ошибка посреди миграции откатывает всё: и карточки, и процесс.
func TestMigrationRollbackMidway(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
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
	if Status(t, s, a) != "todo" || LogHas(t, s, a, "изменён процесс") {
		t.Fatal("карточка уехала, хотя миграция упала")
	}

	b := Mk(t, s, "b", InStrict)
	SetStatus(t, s, b, "doing")
	in := StrictFlow()
	in.Statuses = append(in.Statuses[:1:1], in.Statuses[2:]...)
	in.Transitions = nil
	in.Mapping = map[string]string{"doing": "review"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err == nil {
		t.Fatal("ждали ошибку")
	}
	w, _ := issue.LoadWorkflow(context.Background(), s.WorkflowRepo(), wf.ID)
	if w.Status("doing") == nil || Status(t, s, b) != "doing" || len(w.Transitions) == 0 {
		t.Fatalf("процесс или карточка изменились: %+v, %s", w, Status(t, s, b))
	}
	// Снимок не удался — миграция и не начиналась.
	migrationHook = nil
	s.Snapshot = func(context.Context) error { return errors.New("диск полон") }
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("без снимка: %v", err)
	}
	if Status(t, s, b) != "doing" {
		t.Fatal("без снимка карточка уехала")
	}
}

// Логика по категориям на своём процессе: бэклог, доска, закрытие, блокеры,
// done_at, сводка.
func TestCategoryLogicOnCustomWorkflow(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	blocker := Mk(t, s, "блокер", InStrict, WithPoints(3))
	waiting := Mk(t, s, "ждёт", InStrict, func(n *NewTask) { n.BlockedBy = []int64{blocker} })

	backlog, _ := s.List(ctx, Filter{Backlog: true, Project: "strict"})
	if len(backlog) != 2 {
		t.Fatalf("бэклог по категории: %d", len(backlog))
	}
	SetStatus(t, s, blocker, "doing")
	board, _ := s.List(ctx, Filter{Category: []string{"active", "waiting", "done"}, Project: "strict"})
	if len(board) != 1 || board[0].ID != blocker || board[0].Category != "active" {
		t.Fatalf("доска: %+v", board)
	}
	if b, _ := s.List(ctx, Filter{Blocked: true}); len(b) != 1 || b[0].ID != waiting {
		t.Fatalf("стоящие: %+v", b)
	}
	SetStatus(t, s, blocker, "review")
	if b, _ := s.List(ctx, Filter{Category: []string{"waiting"}}); len(b) != 1 || b[0].ID != blocker {
		t.Fatalf("review — категория waiting, стоит и без блокера: %+v", b)
	}
	SetStatus(t, s, blocker, "shipped")
	tk, _ := s.Get(ctx, blocker)
	if tk.DoneAt == "" || tk.Category != "done" {
		t.Fatalf("shipped без done_at: %+v", tk)
	}
	if w, _ := s.Get(ctx, waiting); len(w.OpenBlockers) != 0 {
		t.Fatalf("блокер в shipped (done) не разрешён: %+v", w.OpenBlockers)
	}
	if !LogHas(t, s, waiting, "Unblocked: ") {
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

// Удаление проекта: с задачами — только с числом задач и после снимка.
func TestDeleteProject(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	Mk(t, s, "a", InStrict)
	snaps := 0
	s.Snapshot = func(context.Context) error { snaps++; return nil }
	var ce *ConfirmError
	if err := s.DeleteProject(ctx, "strict", 0, "test"); !errors.As(err, &ce) || ce.Count != 1 {
		t.Fatalf("без подтверждения: %v", err)
	}
	if err := s.DeleteProject(ctx, "strict", 1, "test"); err != nil || snaps != 1 {
		t.Fatalf("удаление: %v, снимков %d", err, snaps)
	}
	if _, err := s.Project(ctx, "strict"); !errors.Is(err, i18n.ErrNotFound) {
		t.Fatalf("проект остался: %v", err)
	}
}
