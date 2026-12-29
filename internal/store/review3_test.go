package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Иначе прежний ключ находил бы чужую задачу.
func TestPrefixHistoryNotReused(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "alpha", Prefix: Ptr("ALP"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	old := Mk(t, s, "старая", func(n *NewTask) { n.Project = "alpha" })
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("ALF"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateProject(ctx, ProjectInput{Key: "beta", Prefix: Ptr("alp"), Author: "test"})
	if !errors.Is(err, i18n.ErrConflict) || !strings.Contains(err.Error(), "was used before") {
		t.Fatalf("префикс из истории: %v", err)
	}
	p, err := s.CreateProject(ctx, ProjectInput{Key: "alpine", Author: "test"})
	if err != nil || p.Prefix == "ALP" || p.Prefix == "ALF" {
		t.Fatalf("выведенный префикс: %v %+v", err, p)
	}
	if _, err := s.UpdateProject(ctx, "alpine", ProjectInput{Prefix: Ptr("ALP"), Author: "test"}); err == nil {
		t.Fatal("смена на префикс из истории")
	}
	Mk(t, s, "новая в alpine", func(n *NewTask) { n.Project = "alpine" })
	if id, err := s.Resolve(ctx, "ALP-1"); err != nil || id != old {
		t.Fatalf("прежний ключ ALP-1 → #%d (%v), ждали #%d", id, err, old)
	}
	// Ведущие нули: TSK-012 — это TSK-12, и по истории тоже.
	if id, err := s.Resolve(ctx, "alp-001"); err != nil || id != old {
		t.Fatalf("ALP-001 → #%d (%v)", id, err)
	}
	if id, err := s.Resolve(ctx, "ALF-0001"); err != nil || id != old {
		t.Fatalf("ALF-0001 → #%d (%v)", id, err)
	}
	if _, err := s.Resolve(ctx, "ALF-0"); err == nil {
		t.Fatal("ключ с номером 0")
	}
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("alf"), Name: Ptr("Альфа"), Author: "test"}); err != nil {
		t.Fatalf("тот же префикс: %v", err)
	}
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("  "), Author: "test"}); err == nil || !strings.Contains(err.Error(), "empty key prefix") {
		t.Fatalf("пустой префикс: %v", err)
	}
	if _, err := s.ArchiveProject(ctx, "alpha", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("ALX"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("префикс архивного проекта: %v", err)
	}
}

func TestRemainingInMinutes(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	id := Mk(t, s, "час", func(n *NewTask) { n.Project = "infra"; n.Hours = PtrF(1) })
	for i := 0; i < 3; i++ {
		Must(t, ErrOnly(s.LogWork(ctx, id, LogWorkInput{Time: "20m", Author: "claude-test"})))
	}
	tk, _ := s.Get(ctx, id)
	if *tk.RemainingMin != 0 || tk.SpentMin != 60 || *tk.RemainingHours != 0 || tk.TimeOver() || tk.TimePct() != 100 {
		t.Fatalf("3×20м против часа: остаток %d, потрачено %d", *tk.RemainingMin, tk.SpentMin)
	}
	ws, _ := s.Worklogs(ctx, id)
	Must(t, s.DeleteWorklog(ctx, ws[1].ID, "claude-test", false))
	if tk, _ := s.Get(ctx, id); *tk.RemainingMin != 20 {
		t.Fatalf("после удаления: %d", *tk.RemainingMin)
	}
	id2 := Mk(t, s, "десять", func(n *NewTask) { n.Project = "infra"; n.Hours = PtrF(10) })
	for i := 0; i < 30; i++ {
		Must(t, ErrOnly(s.LogWork(ctx, id2, LogWorkInput{Hours: 1.0 / 3, Author: "claude-test"})))
	}
	if tk, _ := s.Get(ctx, id2); *tk.RemainingMin != 0 || tk.SpentMin != 600 {
		t.Fatalf("30×20м: остаток %d, потрачено %d", *tk.RemainingMin, tk.SpentMin)
	}
	for _, h := range []float64{0.001, 0.008} {
		if _, err := s.LogWork(ctx, id2, LogWorkInput{Hours: h, Author: "claude-test"}); err == nil {
			t.Errorf("часы %v приняты", h)
		}
	}
	if _, err := s.LogWork(ctx, id2, LogWorkInput{Time: "0.2m", Author: "claude-test"}); err == nil {
		t.Error("0.2 минуты принято")
	}
}

func TestParallelCreatesGetDistinctKeys(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	const n = 24
	keys := make([]string, n)
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tk, err := s.Create(ctx, NewTask{Title: "п" + Itoa(int64(i)), Project: "infra", Author: "test"})
			if err != nil {
				errs <- err
				return
			}
			keys[i] = tk.Key
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	sort.Strings(keys)
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] || !strings.HasPrefix(k, "INF-") {
			t.Fatalf("ключи: %v", keys)
		}
		seen[k] = true
	}
	for i := 1; i <= n; i++ {
		if !seen["INF-"+Itoa(int64(i))] {
			t.Fatalf("нет INF-%d: %v", i, keys)
		}
	}
}

// Переоткрытая задача выходит из закрытого спринта и снова планируется;
// отчёт закрытого спринта читает замороженный состав и не меняется.
func TestReopenedTaskLeavesClosedSprint(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	c1 := MkSprint(t, s, "infra", "С1", 0)
	c2 := MkSprint(t, s, "infra", "С2", 0)
	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1" }
	a := Mk(t, s, "a", in, func(n *NewTask) { n.Points = PtrInt(3) })
	b := Mk(t, s, "b", in, func(n *NewTask) { n.Points = PtrInt(2) })
	tail := Mk(t, s, "хвост", in, func(n *NewTask) { n.Points = PtrInt(8) })
	Must(t, ErrOnly(s.StartSprint(ctx, c1.ID, SprintInput{Author: "test"})))
	SetStatus(t, s, a, "done")
	SetStatus(t, s, b, "done")
	Must(t, ErrOnly(s.CompleteSprint(ctx, c1.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	report := func() (int, int, int, []int64) {
		t.Helper()
		sp, err := s.Sprint(ctx, c1.ID)
		if err != nil {
			t.Fatal(err)
		}
		ts, _ := s.SprintTasks(ctx, c1.ID)
		ids := []int64{}
		for _, x := range ts {
			ids = append(ids, x.ID)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		return sp.Tasks, sp.Points, sp.DonePoints, ids
	}
	n0, p0, d0, ids0 := report()
	if n0 != 3 || p0 != 13 || d0 != 5 || len(ids0) != 3 {
		t.Fatalf("отчёт при завершении: %d задач, %d/%d SP, %v", n0, d0, p0, ids0)
	}
	for name, p := range map[string]Patch{"в бэклог": {Sprint: Ptr("")}, "в С2": {Sprint: Ptr("С2")}, "SP": {Points: PtrInt(1)}} {
		p.Author = "test"
		if _, err := s.Update(ctx, a, p); err == nil {
			t.Errorf("сделанная, %s: принято", name)
		}
	}
	SetStatus(t, s, a, "in_progress")
	tk, _ := s.Get(ctx, a)
	if tk.SprintID != nil || !LogHas(t, s, a, "Sprint: removed from the closed sprint «С1» (reopened)") {
		t.Fatalf("переоткрытая: %+v", tk)
	}
	if _, err := s.Update(ctx, a, Patch{Sprint: Ptr("С2"), Points: PtrInt(5), Author: "test"}); err != nil {
		t.Fatalf("переоткрытую не спланировать: %v", err)
	}
	if tk, err := s.Update(ctx, b, Patch{Status: Ptr("todo"), Sprint: Ptr(Itoa(c2.ID)), Author: "test"}); err != nil || tk.SprintName != "С2" {
		t.Fatalf("переоткрыть сразу в С2: %v %+v", err, tk)
	}
	if n, p, d, ids := report(); n != n0 || p != p0 || d != d0 || len(ids) != 3 || ids[0] != a || ids[1] != b || ids[2] != tail {
		t.Fatalf("отчёт поплыл: %d задач, %d/%d SP, %v", n, d, p, ids)
	}
	if sp, _ := s.Sprint(ctx, c2.ID); sp.Tasks != 2 || sp.Points != 7 {
		t.Fatalf("С2: %+v", sp)
	}
	if tk, _ := s.Get(ctx, tail); tk.SprintID != nil {
		t.Fatalf("хвост: %+v", tk)
	}
	before, _ := s.Burndown(ctx, c1.ID)
	SetStatus(t, s, a, "done")
	after, _ := s.Burndown(ctx, c1.ID)
	if len(before) != len(after) || *before[0].Remaining != *after[0].Remaining {
		t.Fatal("burndown закрытого изменился")
	}
}

func TestWorkflowSwitchReopenDetachesFromClosedSprint(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	sp := MkSprint(t, s, "infra", "С1", 0)
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1"; n.Points = PtrInt(3) })
	Must(t, ErrOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	SetStatus(t, s, a, "done")
	Must(t, ErrOnly(s.CompleteSprint(ctx, sp.ID, CompleteInput{Author: "test"})))
	plan, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID, DryRun: true, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	mapping := map[string]string{}
	for _, m := range plan.Moves {
		mapping[m.From] = m.To
	}
	mapping["done"] = "doing"
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID, Mapping: mapping, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, a)
	if tk.Status != "doing" || tk.SprintID != nil || !LogHas(t, s, a, "Sprint: removed from the closed sprint «С1» (reopened): project workflow changed") {
		t.Fatalf("после смены процесса: %+v", tk)
	}
	if b, _ := s.Sprint(ctx, sp.ID); b.Points != 3 || b.DonePoints != 3 {
		t.Fatalf("отчёт закрытого: %+v", b)
	}
	ts, _ := s.SprintTasks(ctx, sp.ID)
	if len(ts) != 1 || !ts[0].LeftSprint {
		t.Fatalf("метка «вынута» в списке закрытого: %+v", ts)
	}
}

func TestWorklogOwnerEntryAndRestoreClamp(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	id := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra"; n.Hours = PtrF(5) })
	w, _ := s.LogWork(ctx, id, LogWorkInput{Time: "1h", Author: "владелец"})
	if err := s.DeleteWorklog(ctx, w.ID, "владелец", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("запись владельца по токену: %v", err)
	}
	Must(t, ErrOnly(s.Update(ctx, id, Patch{Remaining: PtrF(maxHours), Author: "test"})))
	Must(t, s.DeleteWorklog(ctx, w.ID, "владелец", true))
	if tk, _ := s.Get(ctx, id); *tk.ExplicitMin != maxHours*60 {
		t.Fatalf("восстановление за потолок: %d", *tk.ExplicitMin)
	}
}

func TestProjectReturnsToOwnPrefix(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "alpha", Prefix: Ptr("ALP"), Author: "test"})))
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "beta", Prefix: Ptr("BET"), Author: "test"})))
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "alpha" })
	Must(t, ErrOnly(s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("ALF"), Author: "test"})))
	if p, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("ALP"), Author: "test"}); err != nil || p.Prefix != "ALP" {
		t.Fatalf("возврат своего префикса: %v", err)
	}
	if id, _ := s.Resolve(ctx, "ALF-1"); id != a {
		t.Fatal("ALF-1 потерялся")
	}
	b := Mk(t, s, "b", func(n *NewTask) { n.Project = "alpha" })
	Must(t, ErrOnly(s.Update(ctx, b, Patch{Project: Ptr("beta"), Author: "test"})))
	Must(t, ErrOnly(s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("ALQ"), Author: "test"})))
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: Ptr("ALP"), Author: "test"}); err == nil {
		t.Fatal("возврат префикса, ключи которого ведут в другой проект")
	}
	if _, err := s.UpdateProject(ctx, "beta", ProjectInput{Prefix: Ptr("ALP"), Author: "test"}); err == nil {
		t.Fatal("чужой проект взял прежний префикс")
	}
}
