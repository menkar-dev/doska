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

func TestCreateOnlyInBacklogStatus(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	for _, st := range []string{"doing", "shipped", "review"} {
		if _, err := s.Create(ctx, NewTask{Title: "x", Project: "strict", Status: st, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("создание в %s: %v", st, err)
		}
	}
	if _, err := s.Create(ctx, NewTask{Title: "x", Project: "infra", Status: "done", Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("создание сразу в done: %v", err)
	}
	if tk, err := s.Create(ctx, NewTask{Title: "x", Project: "strict", Status: "new", Author: "test"}); err != nil || tk.Status != "new" {
		t.Fatalf("создание в статусе бэклога: %v", err)
	}
}

// Явный статус — только выбранный по категории или один разрешённый шаг от него, причём шаг категории должен разрешать и процесс-источник.
func TestProjectHopBypassClosed(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	id := Mk(t, s, "строгая", InStrict)
	SetStatus(t, s, id, "doing")
	infra, strict := "infra", "strict"
	done := "done"
	if _, err := s.Update(ctx, id, Patch{Project: &infra, Status: &done, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("прыжок с явным done: %v", err)
	}
	if tk, _ := s.Get(ctx, id); tk.Project != "strict" || tk.Status != "doing" {
		t.Fatalf("отказ, а задача изменилась: %+v", tk)
	}
	if tk, err := s.Update(ctx, id, Patch{Project: &infra, Author: "test"}); err != nil || tk.Status != "ready" {
		t.Fatalf("перенос по категории: %v %+v", err, tk)
	}
	shipped := "shipped"
	if _, err := s.Update(ctx, id, Patch{Project: &strict, Status: &shipped, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("возврат с явным shipped: %v", err)
	}
	review := "review"
	if tk, err := s.Update(ctx, id, Patch{Project: &strict, Status: &review, Author: "test"}); err != nil || tk.Status != "review" {
		t.Fatalf("возврат с review: %v %+v", err, tk)
	}
}

func TestSameKeyDifferentCategoryMove(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	in := StrictFlow()
	in.Name = "Done — это в работе"
	in.Statuses = []workflow.WStatus{{Key: "todo", Label: "Новая", Category: "backlog"}, {Key: "done", Label: "Доводим", Category: "active"},
		{Key: "closed", Label: "Закрыта", Category: "done"}}
	in.Transitions = nil
	w, err := s.CreateWorkflow(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "odd", WorkflowID: w.ID}); err != nil {
		t.Fatal(err)
	}
	blocker := Mk(t, s, "блокер", func(n *NewTask) { n.Project = "infra" })
	blocked := Mk(t, s, "ждёт", func(n *NewTask) { n.BlockedBy = []int64{blocker} })
	SetStatus(t, s, blocker, "done")
	if tk, _ := s.Get(ctx, blocker); tk.DoneAt == "" {
		t.Fatal("done без done_at")
	}
	odd := "odd"
	tk, err := s.Update(ctx, blocker, Patch{Project: &odd, Author: "test"})
	if err != nil || tk.Status != "done" || tk.Category != "active" || tk.DoneAt != "" {
		t.Fatalf("перенос в процесс, где done — active: %v %+v", err, tk)
	}
	if !LogHas(t, s, blocker, "State: Done → Доводим") {
		t.Fatal("нет события о смене категории при том же ключе")
	}
	if b, _ := s.Get(ctx, blocked); len(b.OpenBlockers) != 1 || !LogHas(t, s, blocked, "reopened") {
		t.Fatalf("блокер снова открыт, а задача не знает: %+v", b.OpenBlockers)
	}
}

func TestCategoryChangeOnKeptStatusIsMigration(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	SetStatus(t, s, a, "doing")
	SetStatus(t, s, a, "review")
	snaps := 0
	s.Snapshot = func(context.Context) error { snaps++; return nil }
	in := StrictFlow()
	in.Statuses[2].Category = "done"
	in.DryRun = true
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || len(plan.Moves) != 1 || plan.Moves[0].From != "review" || plan.Moves[0].To != "review" || plan.Moves[0].Count != 1 {
		t.Fatalf("предпросмотр смены категории: %v %+v", err, plan)
	}
	in.DryRun = false
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Moved != 1 || snaps != 1 {
		t.Fatalf("применение: %v %+v, снимков %d", err, plan, snaps)
	}
	tk, _ := s.Get(ctx, a)
	if tk.DoneAt == "" || tk.Category != "done" || !LogHas(t, s, a, "category «"+workflow.CategoryLabel("waiting")+"» → «"+workflow.CategoryLabel("done")+"»") {
		t.Fatalf("после смены категории: %+v", tk)
	}
}

// Применение заново считает план внутри транзакции и без соответствия ничего не делает.
func TestCardEditedBetweenDryRunAndApply(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	in := StrictFlow()
	in.Statuses = append(in.Statuses[:2:2], in.Statuses[3:]...)
	in.Transitions = nil
	in.DryRun = true
	if plan, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil || len(plan.Moves) != 0 {
		t.Fatalf("предпросмотр: в review пусто: %v %+v", err, plan)
	}
	SetStatus(t, s, a, "doing")
	SetStatus(t, s, a, "review")
	in.DryRun = false
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("применение без соответствия для новой карточки: %v", err)
	}
	if w, _ := issue.LoadWorkflow(context.Background(), s.WorkflowRepo(), wf.ID); w.Status("review") == nil || Status(t, s, a) != "review" {
		t.Fatal("отказ, а процесс или карточка изменились")
	}
}

func TestLabelAndWorkflowOpsSkipArchived(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	live := Mk(t, s, "живая", func(n *NewTask) { n.Project = "infra"; n.Tags = []string{"x"}; n.CreateLabels = true })
	arch := Mk(t, s, "в архиве", func(n *NewTask) { n.Project = "strict"; n.Tags = []string{"x"} })
	SetStatus(t, s, arch, "doing")
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "y", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchiveProject(ctx, "strict", true, "test"); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Detail(ctx, arch)

	res, err := s.MergeLabel(ctx, "x", "y", "test")
	if err != nil || res.Skipped != 1 {
		t.Fatalf("слияние: %v %+v", err, res)
	}
	if tk, _ := s.Get(ctx, live); strings.Join(tk.Tags, ",") != "y" {
		t.Fatalf("живая после слияния: %v", tk.Tags)
	}
	if tk, _ := s.Get(ctx, arch); strings.Join(tk.Tags, ",") != "x" {
		t.Fatalf("архивная после слияния: %v", tk.Tags)
	}
	if _, err := s.DeleteLabel(ctx, "x", 0, "test"); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("удаление метки архивной задачи: %v", err)
	}
	in := StrictFlow()
	in.Statuses[1].Category = "waiting"
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || plan.Skipped != 1 || plan.Moved != 0 {
		t.Fatalf("процесс с архивной карточкой: %v %+v", err, plan)
	}
	after, _ := s.Detail(ctx, arch)
	if len(after.Log) != len(before.Log) || after.UpdatedAt != before.UpdatedAt {
		t.Fatal("операции над метками и процессом тронули архивную задачу")
	}
	b := Mk(t, s, "блокер", func(n *NewTask) { n.Project = "infra" })
	if _, err := s.UnarchiveProject(ctx, "strict", "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(ctx, b, "blocks", arch, "test"); err != nil {
		t.Fatal(err)
	}
	s.ArchiveProject(ctx, "strict", true, "test")
	n0 := len(mustDetail(t, s, arch).Log)
	SetStatus(t, s, b, "done")
	if n := len(mustDetail(t, s, arch).Log); n != n0 {
		t.Fatal("событие о блокере в архивной задаче")
	}
}

func mustDetail(t *testing.T, s *Store, id int64) *TaskDetail {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLabelNamesUniqueIgnoringCase(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "ui", Name: Ptr("Интерфейс"), Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "ui2", Name: Ptr("ИНТЕРФЕЙС"), Author: "t"}); !errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("имя другим регистром: %v", err)
	}
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "web", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateLabel(ctx, "web", LabelInput{Name: Ptr("интерфейс"), Author: "t"}); !errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("переименование в чужое имя: %v", err)
	}
}

func TestSameWorkflowSwitchNoAudit(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	std, _ := s.WorkflowRepo().DefaultWorkflowID(context.Background())
	n0, _ := s.Audit(ctx, 100)
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: std, Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if n1, _ := s.Audit(ctx, 100); len(n1) != len(n0) {
		t.Fatal("запись в журнале настроек при смене процесса на тот же")
	}
}
