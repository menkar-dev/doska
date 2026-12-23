package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// secondClose — «Спринт 1 (continued)» тоже завершён: хвост c прошёл два спринта и сидит в третьем.
func secondClose(t *testing.T, w *store.HistWorld) {
	t.Helper()
	ctx := context.Background()
	id := store.MustSprintID(t, w.S, "Спринт 1 (continued)")
	if _, err := w.S.StartSprint(ctx, id, store.SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.S.CompleteSprint(ctx, id, store.CompleteInput{MoveTo: "new", Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

func pathOf(t *testing.T, s *store.Store, id int64) string {
	t.Helper()
	d, err := New(s).Tasks().Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range NewTaskDetailDTO(d).Sprints {
		pts := "-"
		if p.Points != nil {
			pts = fmt.Sprint(*p.Points)
		}
		out = append(out, strings.Join(strings.Fields(p.State+" "+p.Outcome+" "+pts), " "))
	}
	return strings.Join(out, ", ")
}

func TestTaskSprintPath(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	secondClose(t, w)
	loose := store.Mk(t, w.S, "Вне спринтов", func(n *store.NewTask) { n.Project = "infra" })
	for _, c := range []struct {
		name string
		id   int64
		want string
	}{
		{"перенесённая дважды", w.C, "closed carried_over 8, closed carried_over 8, planned -"},
		{"сделанная", w.A, "closed done 5"},
		{"отменённая", w.D, "closed cancelled 2"},
		{"вне спринтов", loose, ""},
	} {
		if got := pathOf(t, w.S, c.id); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.want)
		}
	}
	// Переоткрытая после закрытия: прошлый исход остаётся.
	store.SetStatus(t, w.S, w.B, "todo")
	if got := pathOf(t, w.S, w.B); !strings.HasPrefix(got, "closed done 3") {
		t.Errorf("переоткрытая: %q", got)
	}
	// Перенос между открытыми спринтами историей не считается.
	other := store.MkSprint(t, w.S, "infra", "Запасной", 0)
	if _, err := w.S.Update(ctx, w.C, store.Patch{Sprint: store.Ptr(store.Itoa(other.ID)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, w.S, w.C); got != "closed carried_over 8, closed carried_over 8, planned -" {
		t.Errorf("после ручного переноса: %q", got)
	}
	d, err := New(w.S).Tasks().Detail(ctx, loose)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(NewTaskDetailDTO(d)); strings.Contains(string(b), `"sprints"`) {
		t.Error("у задачи без спринтов поле sprints лишнее")
	}
}

func TestJQLSprintCount(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	secondClose(t, w)
	loose := store.Mk(t, w.S, "Вне спринтов", func(n *store.NewTask) { n.Project = "infra" })
	all := []int64{w.A, w.B, w.C, w.D, w.X, loose} // спринтов: 1, 1, 3, 1, 1, 0
	one := []int64{w.A, w.B, w.D, w.X}
	for q, want := range map[string][]int64{
		"sprintCount > 1":          {w.C},
		"sprintcount = 3":          {w.C},
		"sprintCount = 1":          one,
		"sprintCount != 1":         {w.C, loose},
		"sprintCount != 0":         append([]int64{w.C}, one...),
		"sprintCount = 0":          {loose},
		"sprintCount < 2":          append([]int64{loose}, one...),
		"sprintCount <= 1":         append([]int64{loose}, one...),
		"sprintCount >= 0":         all,
		"sprintCount > -1":         all,
		"sprintCount < 0":          nil,
		"sprintCount IS EMPTY":     {loose},
		"sprintCount IS NOT EMPTY": append([]int64{w.C}, one...),
		"NOT sprintCount > 1":      append([]int64{loose}, one...),
		`sprint = "Спринт 1" AND sprintCount > 1`: {w.C},
	} {
		ts, err := w.S.List(ctx, store.Filter{JQL: q})
		if err != nil {
			t.Errorf("%s: %v", q, err)
			continue
		}
		var got []int64
		for _, x := range ts {
			if slices.Contains(all, x.ID) {
				got = append(got, x.ID)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, ждали %v", q, got, want)
		}
	}
	for _, q := range []string{"sprintCount = много", "sprintCount > 99999999999", "sprintCount IN (1, 2)", "sprintCount ~ 1"} {
		if _, err := w.S.List(ctx, store.Filter{JQL: q}); err == nil {
			t.Errorf("%s: ждали отказ", q)
		}
	}
}

func TestReportsCarriedOver(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	svc := New(w.S)
	v, err := svc.Reports().Velocity(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if x := v.Sprints[0]; x.Done != 9 || x.CarriedOver != 8 || x.CarriedOverTasks != 1 {
		t.Fatalf("velocity: %+v", x)
	}
	rep, err := svc.Reports().Burndown(ctx, store.Itoa(w.Sp.ID))
	if err != nil {
		t.Fatal(err)
	}
	c, err := svc.Tasks().Get(ctx, w.C)
	if err != nil {
		t.Fatal(err)
	}
	if co := rep.CarriedOver; co == nil || co.Tasks != 1 || co.Points != 8 || !slices.Equal(co.Keys, []string{c.Handle()}) {
		t.Fatalf("перенесённое: %+v", co)
	}
	// Объём в шапке старого спринта больше восстановленного состава: перенесённое считается по составу, как в burndown.
	if _, err := w.S.DB.Exec(`UPDATE sprints SET scope_points = scope_points + 5 WHERE id = ?`, w.Sp.ID); err != nil {
		t.Fatal(err)
	}
	if v, err := svc.Reports().Velocity(ctx, 5); err != nil || v.Sprints[0].CarriedOver != 8 || v.Sprints[0].CarriedOverTasks != 1 {
		t.Fatalf("velocity при неполном составе: %+v %v", v, err)
	}
	// Идущий спринт: про перенос говорить рано.
	id := store.MustSprintID(t, w.S, "Спринт 1 (continued)")
	if open, err := svc.Reports().Burndown(ctx, store.Itoa(id)); err != nil || open.CarriedOver != nil {
		t.Fatalf("незакрытый: %+v %v", open, err)
	}
	// Ограниченный читатель не узнаёт о чужих задачах ни числом, ни ключом.
	if _, err := w.S.DB.Exec(`UPDATE tasks SET project = 'other' WHERE id = ?`, w.C); err != nil {
		t.Fatal(err)
	}
	viewer := issue.WithPrincipal(ctx, &issue.Principal{UserID: 99, Name: "v", Roles: map[string]string{"infra": store.RoleViewer}})
	if co, err := svc.Sprints().CarriedOver(viewer, rep.Sprint); err != nil || co.Tasks != 0 || len(co.Keys) != 0 {
		t.Fatalf("чужая задача видна: %+v %v", co, err)
	}
}
