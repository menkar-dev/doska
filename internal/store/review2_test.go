package store

import (
	"context"
	"database/sql"
	"errors"
	"github.com/menkar-dev/doska/internal/issue"
	"os"
	"path/filepath"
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

// Перенос между проектами не обходит процесс: явный статус — только тот, что
// выбран по категории, или один разрешённый шаг от него, и шаг категории
// должен разрешать и процесс, из которого задача уходит.
func TestProjectHopBypassClosed(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	id := Mk(t, s, "строгая", InStrict)
	SetStatus(t, s, id, "doing")
	infra, strict := "infra", "strict"
	done := "done"
	// doing → (Стандартный) done: в «Строгом» из «Делаем» в done нельзя.
	if _, err := s.Update(ctx, id, Patch{Project: &infra, Status: &done, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("прыжок с явным done: %v", err)
	}
	if tk, _ := s.Get(ctx, id); tk.Project != "strict" || tk.Status != "doing" {
		t.Fatalf("отказ, а задача изменилась: %+v", tk)
	}
	// Без статуса — по категории; в «Standard» первый активный статус — очередь ready.
	if tk, err := s.Update(ctx, id, Patch{Project: &infra, Author: "test"}); err != nil || tk.Status != "ready" {
		t.Fatalf("перенос по категории: %v %+v", err, tk)
	}
	// Обратно с явным shipped: из «Делаем» (по категории) в shipped нельзя.
	shipped := "shipped"
	if _, err := s.Update(ctx, id, Patch{Project: &strict, Status: &shipped, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("возврат с явным shipped: %v", err)
	}
	// Явный статус, до которого один разрешённый шаг, — можно: doing → review.
	review := "review"
	if tk, err := s.Update(ctx, id, Patch{Project: &strict, Status: &review, Author: "test"}); err != nil || tk.Status != "review" {
		t.Fatalf("возврат с review: %v %+v", err, tk)
	}
}

// Тот же ключ статуса в другом процессе, но другая категория: done_at,
// событие и блокеры — по категории.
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

// Смена категории у оставшегося статуса — тоже миграция: снимок и событие на
// каждой карточке.
func TestCategoryChangeOnKeptStatusIsMigration(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	SetStatus(t, s, a, "doing")
	SetStatus(t, s, a, "review")
	snaps := 0
	s.Snapshot = func(context.Context) error { snaps++; return nil }
	in := StrictFlow()
	in.Statuses[2].Category = "done" // review становится закрытым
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

// Карточку перевели между предпросмотром и применением: применение заново
// считает план внутри транзакции и без соответствия ничего не делает.
func TestCardEditedBetweenDryRunAndApply(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	in := StrictFlow()
	in.Statuses = append(in.Statuses[:2:2], in.Statuses[3:]...) // убрать review
	in.Transitions = nil
	in.DryRun = true
	if plan, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil || len(plan.Moves) != 0 {
		t.Fatalf("предпросмотр: в review пусто: %v %+v", err, plan)
	}
	SetStatus(t, s, a, "doing")
	SetStatus(t, s, a, "review") // агент успел перевести
	in.DryRun = false
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, i18n.ErrInvalid) {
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

	// Слияние: архивная задача не тронута, метка x остаётся ради неё.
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
	// Удаление x: снимать не с кого, кроме архивной — отказ с объяснением.
	if _, err := s.DeleteLabel(ctx, "x", 0, "test"); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("удаление метки архивной задачи: %v", err)
	}
	// Смена категории статуса doing: архивную карточку не трогаем, считаем.
	in := StrictFlow()
	in.Statuses[1].Category = "waiting"
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || plan.Skipped != 1 || plan.Moved != 0 {
		t.Fatalf("процесс с архивной карточкой: %v %+v", err, plan)
	}
	// Удалить статус с карточкой архивного проекта нельзя.
	in = StrictFlow()
	in.Statuses = append(in.Statuses[:1:1], in.Statuses[2:]...)
	in.Transitions = nil
	in.Mapping = map[string]string{"doing": "review"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("удаление статуса с архивной карточкой: %v", err)
	}
	after, _ := s.Detail(ctx, arch)
	if len(after.Log) != len(before.Log) || after.UpdatedAt != before.UpdatedAt {
		t.Fatal("операции над метками и процессом тронули архивную задачу")
	}
	// Закрытие блокера не пишет событий архивной задаче.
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

func TestMigrationPreflightFixesV1Data(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v1.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0].sql + `; PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("я", 300)
	ins := `INSERT INTO tasks(id, title, description, status, project, priority, refs, due, points, hours, value, rank, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`
	MustExec(t, db, ins, 1, long, strings.Repeat("ж", 40000), "", " infra ", 9, "", "31.12.2026", 4, -1.0, 7, "a0")
	MustExec(t, db, ins, 2, "   ", "", "todo", strings.Repeat("p", 70), 2, "", nil, 3, nil, nil, "b")
	MustExec(t, db, ins, 3, "норм", "", "todo", "ok", 2, "", nil, nil, nil, nil, "C!")
	MustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES ('relates_to', 3, 1, 'x'), ('weird', 1, 2, 'x')`)
	MustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'note', '', 't', 'x')`)
	MustExec(t, db, `INSERT INTO task_tags(task_id, tag) VALUES (1, '  '), (2, ?), (3, 'ok')`, strings.Repeat("t", 80))
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция данных v1 с нарушениями: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	t1, _ := s.Get(ctx, 1)
	if len([]rune(t1.Title)) != 200 || t1.Status != "todo" || t1.Project != "infra" || t1.Priority != 2 || t1.Due != "" ||
		t1.Points != nil || t1.Hours != nil || t1.Value != nil || len(t1.Description) > 65536 {
		t.Fatalf("#1 после подготовки: %+v", t1)
	}
	t2, _ := s.Get(ctx, 2)
	if t2.Title != "(без заголовка)" || len(t2.Project) != 60 || len(t2.Tags) != 1 || len(t2.Tags[0]) != 60 {
		t.Fatalf("#2 после подготовки: %+v", t2)
	}
	d1, _ := s.Detail(ctx, 1)
	if len(d1.Relations.RelatesTo) != 1 || d1.Log[0].Author != "неизвестно" || d1.Log[0].Kind != "event" {
		t.Fatalf("связи и журнал #1: %+v", d1)
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "backups"))
	if len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), "premigration-schema-v1-") {
		t.Fatalf("снимок перед миграцией схемы: %v", ents)
	}
	if got := CountTasks(t, filepath.Join(dir, "backups", ents[0].Name())); got != 3 {
		t.Fatalf("в снимке %d задач", got)
	}
}
