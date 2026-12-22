package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// without — процесс StrictFlow без статусов keys и без переходов.
func without(keys ...string) WorkflowInput {
	in := StrictFlow()
	in.Transitions = nil
	kept := in.Statuses[:0:0]
	for _, st := range in.Statuses {
		if !strings.Contains(","+strings.Join(keys, ",")+",", ","+st.Key+",") {
			kept = append(kept, st)
		}
	}
	in.Statuses = kept
	return in
}

func remapEvents(t *testing.T, s *Store, id int64) int {
	t.Helper()
	n := 0
	for _, e := range mustDetail(t, s, id).Log {
		if e.Kind == "event" && e.Ev != nil && e.Ev.Key == "ev.status_remap" {
			n++
		}
	}
	return n
}

// Удаление статуса с карточками: без цели — отказ 409 с числом, ничего не меняется; с целью — перенос
// с событием на каждой карточке; пустой статус уходит без цели.
func TestDeleteStatusMovesCardsDOSKA259(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a, b := Mk(t, s, "a", InStrict), Mk(t, s, "b", InStrict)
	for _, id := range []int64{a, b} {
		SetStatus(t, s, id, "doing")
	}
	in := without("doing")
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if !errors.Is(err, i18n.ErrConflict) || !strings.Contains(err.Error(), "2") || plan == nil || len(plan.Moves) != 1 || plan.Moves[0].Count != 2 {
		t.Fatalf("без цели: %v %+v", err, plan)
	}
	if w, _ := issue.LoadWorkflow(ctx, s.WorkflowRepo(), wf.ID); w.Status("doing") == nil || Status(t, s, a) != "doing" || remapEvents(t, s, a) != 0 {
		t.Fatal("отказ, а процесс или карточка изменились")
	}
	in = without("doing")
	in.Mapping = map[string]string{"doing": "review"}
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Moved != 2 || !plan.Applied {
		t.Fatalf("с целью: %v %+v", err, plan)
	}
	for _, id := range []int64{a, b} {
		if Status(t, s, id) != "review" || remapEvents(t, s, id) != 1 {
			t.Fatalf("карточка %d: статус %s, событий переноса %d", id, Status(t, s, id), remapEvents(t, s, id))
		}
	}
	// Пустой статус — без цели и без переездов.
	if plan, err = s.SaveWorkflow(ctx, wf.ID, without("doing", "dropped")); err != nil || plan.Moved != 0 || len(plan.Moves) != 0 {
		t.Fatalf("пустой статус: %v %+v", err, plan)
	}
	if w, _ := issue.LoadWorkflow(ctx, s.WorkflowRepo(), wf.ID); w.Status("dropped") != nil || w.Status("doing") != nil {
		t.Fatal("статусы не удалены")
	}
}

// Два статуса с карточками уходят одним сохранением: цель нужна обоим, переезд — одной записью.
func TestDeleteTwoStatusesAtOnceDOSKA259(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a, b := Mk(t, s, "a", InStrict), Mk(t, s, "b", InStrict)
	SetStatus(t, s, a, "doing")
	SetStatus(t, s, b, "doing")
	SetStatus(t, s, b, "review")
	in := without("doing", "review")
	in.Mapping = map[string]string{"doing": "new"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, i18n.ErrConflict) || Status(t, s, a) != "doing" {
		t.Fatalf("цель только одному из двух: %v, a в %s", err, Status(t, s, a))
	}
	in = without("doing", "review")
	in.Mapping = map[string]string{"doing": "new", "review": "shipped"}
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || plan.Moved != 2 || Status(t, s, a) != "new" || Status(t, s, b) != "shipped" {
		t.Fatalf("два статуса: %v %+v", err, plan)
	}
}

// Последний статус категории backlog: предпросмотр отдаёт план с need_backlog, сохранить без такого статуса
// нельзя, а с новым backlog-статусом карточки переезжают.
func TestDeleteLastBacklogStatusDOSKA259(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", InStrict)
	in := without("new")
	in.DryRun = true
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || !plan.NeedBacklog || len(plan.Moves) != 1 || plan.Moves[0].Count != 1 || !plan.Moves[0].Required {
		t.Fatalf("предпросмотр: %v %+v", err, plan)
	}
	in = without("new")
	in.Mapping = map[string]string{"new": "doing"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); i18n.ErrKey(err) != "err.wf.need_backlog" || Status(t, s, a) != "new" {
		t.Fatalf("сохранение без backlog-статуса: %v", err)
	}
	in = without("new")
	in.Statuses[0].Category = "backlog" // doing принимает новые карточки
	in.Mapping = map[string]string{"new": "doing"}
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Moved != 1 || plan.NeedBacklog || Status(t, s, a) != "doing" {
		t.Fatalf("с новым backlog-статусом: %v %+v", err, plan)
	}
	if n := Mk(t, s, "новая", InStrict); Status(t, s, n) != "doing" {
		t.Fatalf("новая карточка попала в %s", Status(t, s, n))
	}
}

// Карточки архивного проекта уезжают из удаляемого статуса вместе с остальными; в плане их число отдельно,
// проект остаётся архивным.
func TestDeleteStatusMovesArchivedCardsDOSKA259(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "old", WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	live := Mk(t, s, "живая", InStrict)
	arch := Mk(t, s, "в архиве", func(n *NewTask) { n.Project = "old" })
	SetStatus(t, s, live, "doing")
	SetStatus(t, s, arch, "doing")
	if _, err := s.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}
	in := without("doing")
	in.DryRun = true
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || len(plan.Moves) != 1 || plan.Moves[0].Count != 1 || plan.Moves[0].Archived != 1 {
		t.Fatalf("предпросмотр: %v %+v", err, plan)
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, without("doing")); !errors.Is(err, i18n.ErrConflict) || !strings.Contains(err.Error(), "2") {
		t.Fatalf("без цели: %v", err)
	}
	in = without("doing")
	in.Mapping = map[string]string{"doing": "review"}
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Moved != 2 {
		t.Fatalf("перенос: %v %+v", err, plan)
	}
	if Status(t, s, arch) != "review" || remapEvents(t, s, arch) != 1 || Status(t, s, live) != "review" {
		t.Fatalf("архивная в %s, живая в %s", Status(t, s, arch), Status(t, s, live))
	}
	if p, err := s.Project(ctx, "old"); err != nil || !p.Archived {
		t.Fatalf("проект вышел из архива: %v %+v", err, p)
	}
}

// Цель в том же сохранении меняет категорию: приехавшая карточка получает одно событие — о переносе, а событие о
// смене категории — только та, что уже лежала в целевом статусе.
func TestDeleteStatusIntoRecategorizedDOSKA259(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	moved, resident := Mk(t, s, "едет", InStrict), Mk(t, s, "уже там", InStrict)
	SetStatus(t, s, resident, "doing")
	in := without("new")
	in.Statuses[0].Category = "backlog" // doing
	in.Mapping = map[string]string{"new": "doing"}
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || plan.Moved != 2 {
		t.Fatalf("перенос: %v %+v; ждали 2 карточки", err, plan)
	}
	for _, c := range []struct {
		id            int64
		remap, recats int
	}{{moved, 1, 0}, {resident, 0, 1}} {
		n := 0
		for _, e := range mustDetail(t, s, c.id).Log {
			if e.Kind == "event" && e.Ev != nil && e.Ev.Key == "ev.status_cat" {
				n++
			}
		}
		if r := remapEvents(t, s, c.id); r != c.remap || n != c.recats || Status(t, s, c.id) != "doing" {
			t.Errorf("карточка %d: переносов %d (ждали %d), смен категории %d (ждали %d)", c.id, r, c.remap, n, c.recats)
		}
	}
}

// Закрытая карточка архивного проекта не переоткрывается: открытая цель — отказ, закрытая — перенос.
func TestDeleteClosedStatusKeepsArchivedClosedDOSKA259(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "old", WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	arch := Mk(t, s, "в архиве", func(n *NewTask) { n.Project = "old" })
	SetStatus(t, s, arch, "dropped")
	if _, err := s.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}
	in := without("dropped")
	in.Mapping = map[string]string{"dropped": "doing"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); i18n.ErrKey(err) != "err.wf.reopen_archived" || Status(t, s, arch) != "dropped" {
		t.Fatalf("открытая цель: %v, карточка в %s", err, Status(t, s, arch))
	}
	in = without("dropped")
	in.Mapping = map[string]string{"dropped": "shipped"}
	if plan, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Moved != 1 || Status(t, s, arch) != "shipped" {
		t.Fatalf("закрытая цель: %v %+v", err, plan)
	}
}
