package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Оба списка выключены или в режиме none: ничего не проверяется и в ответах нет warnings.
func TestTransitionRulesOffChangesNothing(t *testing.T) {
	st := RuleStore(t)
	ctx := context.Background()
	SetList(t, st, "beta", FieldDoR, "none", true)
	SetList(t, st, "beta", FieldDoD, "block", false)
	for _, p := range []string{"alpha", "beta"} {
		tk := RuleTask(t, st, p, "todo", nil)
		for _, to := range []string{"in_progress", "done"} {
			got, err := st.Update(ctx, tk.ID, Patch{Status: &to, Author: "test"})
			if err != nil {
				t.Fatalf("%s → %s: %v", p, to, err)
			}
			if len(got.Warnings) != 0 {
				t.Fatalf("%s: warnings %v", p, got.Warnings)
			}
			b, _ := json.Marshal(got)
			if strings.Contains(string(b), "warnings") {
				t.Fatalf("%s: warnings в JSON: %s", p, b)
			}
		}
		for _, id := range []int64{tk.ID} {
			if HasEvent(t, st, id, "Moved with unmet") {
				t.Fatal("запись о нарушении при выключенных списках")
			}
		}
	}
	res, err := st.BulkEdit(ctx, BulkInput{IDs: []int64{RuleTask(t, st, "beta", "todo", nil).ID}, Status: "in_progress", Author: "test"})
	if err != nil || len(res.Warnings) != 0 {
		t.Fatalf("bulk: %v %v", err, res)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "warnings") {
		t.Fatalf("warnings в JSON пакета: %s", b)
	}
}

// DoR warn и DoD block в одном проекте; отметки того же запроса учитываются; cancelled, внутри категории,
// перенос в другой проект.
func TestTransitionRulesMixedAndEdges(t *testing.T) {
	st := RuleStore(t)
	ctx := context.Background()
	SetList(t, st, "alpha", FieldDoR, "warn", true)
	SetList(t, st, "alpha", FieldDoD, "block", true)
	st2 := func(s string) *string { return &s }

	a := RuleTask(t, st, "alpha", "todo", nil)
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("in_progress")}); !errors.Is(err, i18n.ErrConflict) || errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("DoR warn: %v", err)
	}
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("in_progress"), AckWarnings: true}); err != nil {
		t.Fatal(err)
	}
	// Внутри категории active DoD не проверяется.
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("qa")}); err != nil {
		t.Fatalf("active → active: %v", err)
	}
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("done")}); !errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("DoD block: %v", err)
	}
	// Отметка и закрытие одним запросом.
	got, err := st.Update(ctx, a.ID, Patch{Status: st2("done"), Fields: map[string]ChecklistOps{FieldDoD: {Check: []string{"tests"}}}, Author: "test"})
	if err != nil || got.Status != "done" || len(got.Warnings) != 0 {
		t.Fatalf("отметить и закрыть: %v %+v", err, got)
	}
	// Отмена не проверяется ни одним из списков.
	c := RuleTask(t, st, "alpha", "todo", nil)
	if _, err := st.Update(ctx, c.ID, Patch{Status: st2("cancelled")}); err != nil {
		t.Fatalf("cancelled из Backlog: %v", err)
	}
	d := RuleTask(t, st, "alpha", "in_progress", nil)
	if _, err := st.Update(ctx, d.ID, Patch{Status: st2("cancelled")}); err != nil {
		t.Fatalf("cancelled из работы: %v", err)
	}
	// Перенос в другой проект: действуют настройки проекта-цели.
	e := RuleTask(t, st, "beta", "in_progress", nil)
	if _, err := st.Update(ctx, e.ID, Patch{Status: st2("done")}); err != nil {
		t.Fatalf("beta без списков: %v", err)
	}
	f := RuleTask(t, st, "beta", "in_progress", nil)
	if _, err := st.Update(ctx, f.ID, Patch{Project: st2("alpha"), Status: st2("done")}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("перенос в alpha с закрытием: %v", err)
	}
	g := RuleTask(t, st, "alpha", "in_progress", nil)
	if _, err := st.Update(ctx, g.ID, Patch{Project: st2("beta"), Status: st2("done")}); err != nil {
		t.Fatalf("перенос в beta с закрытием: %v", err)
	}
}

// Создание сразу в спринт — выход из Backlog, но список новой задачи пуст: проходит в любом режиме.
func TestTransitionRulesCreateIntoSprint(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"block", "warn", "none"} {
		t.Run(mode, func(t *testing.T) {
			st := RuleStore(t)
			if _, err := st.CreateSprint(ctx, SprintInput{Name: Ptr("S"), Author: "test"}); err != nil {
				t.Fatal(err)
			}
			SetList(t, st, "alpha", FieldDoR, mode, true)
			tk, err := st.Create(ctx, NewTask{Title: "T", Project: "alpha", Sprint: "S", Author: "test"})
			if err != nil || tk.Status != "ready" || len(tk.Warnings) != 0 {
				t.Fatalf("%s: %v %+v", mode, err, tk)
			}
		})
	}
}

// Пакет, где есть и мягкие, и жёсткие отказы, отвечает 400 со всеми причинами; одни мягкие — 409.
func TestTransitionRulesMixedBatchStatus(t *testing.T) {
	st := RuleStore(t)
	ctx := context.Background()
	hardT := RuleTask(t, st, "alpha", "in_progress", nil)
	softT := RuleTask(t, st, "beta", "in_progress", nil)
	SetList(t, st, "alpha", FieldDoD, "block", true)
	SetList(t, st, "beta", FieldDoD, "warn", true)
	_, err := st.BulkEdit(ctx, BulkInput{IDs: []int64{hardT.ID, softT.ID}, Status: "done", Author: "test"})
	var be *BulkError
	if !errors.As(err, &be) || len(be.Failures) != 2 || !errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("смешанный пакет: %v", err)
	}
	if _, err = st.BulkEdit(ctx, BulkInput{IDs: []int64{softT.ID}, Status: "done", Author: "test"}); !errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("только мягкие: %v", err)
	}
	// Повтор смешанного пакета с ack остаётся 400: жёсткий отказ не снимается.
	if _, err = st.BulkEdit(ctx, BulkInput{IDs: []int64{hardT.ID, softT.ID}, Status: "done", AckWarnings: true, Author: "test"}); !errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("повтор с ack: %v", err)
	}
}

// Завершение спринта и смена процесса проекта — административные переносы: списки их не проверяют.
func TestTransitionRulesAdminMovesBypass(t *testing.T) {
	ctx := context.Background()
	st := RuleStore(t)
	sp, err := st.CreateSprint(ctx, SprintInput{Name: Ptr("S"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	a := mkIn(t, st, "alpha", "S")
	b := mkIn(t, st, "alpha", "S")
	seedRuleItems(t, st, a, nil)
	if _, err := st.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	done := "done"
	if _, err := st.Update(ctx, b, Patch{Status: &done, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	SetList(t, st, "alpha", FieldDoR, "block", true)
	SetList(t, st, "alpha", FieldDoD, "block", true)
	res, err := st.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "new", Author: "test"})
	if err != nil || len(res.Moved) != 1 || res.Moved[0].ID != a {
		t.Fatalf("завершение с переносом: %v %+v", err, res)
	}
	// Смена процесса проекта: карточки уезжают в другую категорию без проверок.
	s2, wf := FlowStore(t)
	SetList(t, s2, "infra", FieldDoR, "block", true)
	SetList(t, s2, "infra", FieldDoD, "block", true)
	x := Mk(t, s2, "x", func(n *NewTask) { n.Project = "infra" })
	y := Mk(t, s2, "y", func(n *NewTask) { n.Project = "infra" })
	seedRuleItems(t, s2, x, nil)
	seedRuleItems(t, s2, y, nil)
	setStatusUnchecked(t, s2, y, "in_progress")
	if _, err := s2.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID,
		Mapping: map[string]string{"todo": "doing", "in_progress": "shipped"}, Author: "test"}); err != nil {
		t.Fatalf("смена процесса: %v", err)
	}
	if got := Status(t, s2, x); got != "doing" {
		t.Fatalf("x: %s", got)
	}
	if got := Status(t, s2, y); got != "shipped" {
		t.Fatalf("y: %s", got)
	}
}

func mkIn(t *testing.T, st *Store, project, sprint string) int64 {
	t.Helper()
	tk, err := st.Create(context.Background(), NewTask{Title: "T", Project: project, Sprint: sprint, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return tk.ID
}

func setStatusUnchecked(t *testing.T, st *Store, id int64, status string) {
	t.Helper()
	if _, err := st.DB.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, status, id); err != nil {
		t.Fatal(err)
	}
}

// Возврат из cancelled в работу — не выход из Backlog: DoR на нём не срабатывает (rules.go).
func TestTransitionRulesCancelledReopenSkipsDoR(t *testing.T) {
	st := RuleStore(t)
	SetList(t, st, "alpha", FieldDoR, "block", true)
	tk := RuleTask(t, st, "alpha", "todo", nil)
	for _, to := range []string{"cancelled", "in_progress"} {
		if _, err := st.Update(context.Background(), tk.ID, Patch{Status: &to, Author: "test"}); err != nil {
			t.Fatalf("→ %s: %v", to, err)
		}
	}
}
