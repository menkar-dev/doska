package main

import (
	"context"
	"testing"
	"time"
)

// histWorld — закрытый «Спринт 1»: a и b сделаны, c не закончена и уехала в «Спринт 1 (continued)»,
// d отменена, x из другого проекта сделана. Проекты infra и other.
type histWorld struct {
	s          *Store
	sp         *Sprint
	a, b, c, d int64
	x          int64
}

func histSetup(t *testing.T) *histWorld {
	t.Helper()
	s := newTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return day }
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	sp := mkSprint(t, s, "infra", "Спринт 1", 0)
	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "Спринт 1" }
	w := &histWorld{s: s, sp: sp}
	w.a = mk(t, s, "Починить Кириллицу в поиске", in, withPoints(5), func(n *NewTask) { n.Assignee = "alice" })
	w.b = mk(t, s, "Вторая сделанная", in, withPoints(3), func(n *NewTask) { n.Type = "bug" })
	w.c = mk(t, s, "Хвост спринта", in, withPoints(8))
	w.d = mk(t, s, "Отменённая", in, withPoints(2))
	w.x = mk(t, s, "Чужой проект", func(n *NewTask) { n.Project = "other"; n.Sprint = "Спринт 1" }, withPoints(1))
	if _, err := s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	day = day.AddDate(0, 0, 3)
	for _, id := range []int64{w.a, w.b, w.x} {
		setStatus(t, s, id, "done")
	}
	setStatus(t, s, w.d, "cancelled")
	if _, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "new", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return w
}

func rowIDs(rows []*HistRow) []int64 {
	var out []int64
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func hasID(rows []*HistRow, id int64) *HistRow {
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func TestSprintHistoryFrozenComposition(t *testing.T) {
	w := histSetup(t)
	ctx := context.Background()
	h, err := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Done) != 3 || hasID(h.Done, w.a) == nil || hasID(h.Done, w.b) == nil || hasID(h.Done, w.x) == nil {
		t.Fatalf("сделано: %v", rowIDs(h.Done))
	}
	// Хвост восстановлен из журнала, отменённая — в «не сделано», но не в счёте.
	c := hasID(h.Undone, w.c)
	if c == nil || !c.Tail || c.Task.SprintName != "Спринт 1 (continued)" {
		t.Fatalf("хвост: %+v", c)
	}
	if d := hasID(h.Undone, w.d); d == nil || !d.Cancel {
		t.Fatalf("отменённая: %v", rowIDs(h.Undone))
	}
	sp := h.Sprint
	if sp.Tasks != 4 || sp.Done != 3 || sp.Points != 17 || sp.DonePoints != 9 || h.DoneN != 3 || h.DoneSP != 9 || h.UndoneN != 1 || h.UndoneSP != 8 {
		t.Fatalf("сводка: %+v done %d/%d undone %d/%d", sp, h.DoneN, h.DoneSP, h.UndoneN, h.UndoneSP)
	}

	// Задачи меняются после закрытия: переоткрытая и пересчитанная не переписывают историю.
	setStatus(t, w.s, w.b, "todo")
	if _, err := w.s.Update(ctx, w.a, Patch{Title: ptr("Новое название"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.Update(ctx, w.c, Patch{Points: ptrInt(13), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err = w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	b := hasID(h.Done, w.b)
	if b == nil || b.Points == nil || *b.Points != 3 || b.Task.Category == "done" {
		t.Fatalf("переоткрытая b: %+v", b)
	}
	if h.Sprint.DonePoints != 9 || h.Sprint.Done != 3 {
		t.Fatalf("сводка поплыла: %+v", h.Sprint)
	}
	if a := hasID(h.Done, w.a); a == nil || a.Points == nil || *a.Points != 5 || a.Task.Title != "Новое название" {
		t.Fatalf("a: %+v", a)
	}
}

func TestSprintHistoryDeletedTask(t *testing.T) {
	w := histSetup(t)
	ctx := context.Background()
	if _, err := w.s.db.Exec(`DELETE FROM tasks WHERE id = ?`, w.a); err != nil {
		t.Fatal(err)
	}
	h, err := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	r := hasID(h.Done, w.a)
	if r == nil || r.Task != nil || r.Points == nil || *r.Points != 5 {
		t.Fatalf("удалённая задача должна остаться строкой со своими SP: %+v", r)
	}
	if h.Sprint.DonePoints != 9 {
		t.Fatalf("SP удалённой не потерялись: %+v", h.Sprint)
	}
	// Под отбором строки без задачи нет: ответить на него она не может.
	h, err = w.s.SprintHistory(ctx, w.sp.ID, HistFilter{Project: "infra"})
	if err != nil || hasID(h.Done, w.a) != nil {
		t.Fatalf("отбор оставил удалённую: %v %v", err, rowIDs(h.Done))
	}
}

func TestSprintHistoryVisibility(t *testing.T) {
	w := histSetup(t)
	viewer := withPrincipal(context.Background(), &Principal{UserID: 99, Name: "v", Roles: map[string]string{"infra": roleViewer}})
	if _, err := w.s.db.Exec(`DELETE FROM tasks WHERE id = ?`, w.b); err != nil {
		t.Fatal(err)
	}
	h, err := w.s.SprintHistory(viewer, w.sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{w.x, w.b} { // чужой проект и удалённая (проект неизвестен)
		if hasID(h.Done, id) != nil || hasID(h.Undone, id) != nil {
			t.Fatalf("задача #%d видна без доступа", id)
		}
	}
	if h.Sprint.Tasks != 2 || h.Sprint.Done != 1 || h.Sprint.DonePoints != 5 || h.Total != 2 {
		t.Fatalf("счётчики считают скрытое: %+v total %d", h.Sprint, h.Total)
	}
	if hasID(h.Undone, w.c) == nil {
		t.Fatalf("хвост проекта с доступом пропал: %v", rowIDs(h.Undone))
	}
	// Поиск по чужому названию не находит ни задачу, ни спринт по ней.
	cs, err := w.s.ClosedSprints(viewer, "Чужой проект")
	if err != nil || len(cs) != 0 {
		t.Fatalf("поиск нашёл скрытое: %v %d", err, len(cs))
	}
}

func TestSprintHistoryFilters(t *testing.T) {
	w := histSetup(t)
	ctx := context.Background()
	ids := func(f HistFilter) []int64 {
		h, err := w.s.SprintHistory(ctx, w.sp.ID, f)
		if err != nil {
			t.Fatal(err)
		}
		return append(rowIDs(h.Done), rowIDs(h.Undone)...)
	}
	same := func(got []int64, want ...int64) {
		t.Helper()
		ok := len(got) == len(want)
		for _, id := range want {
			ok = ok && hasInt(got, id)
		}
		if !ok {
			t.Fatalf("получили %v, ждали %v", got, want)
		}
	}
	same(ids(HistFilter{Project: "other"}), w.x)
	same(ids(HistFilter{Assignee: "alice"}), w.a)
	same(ids(HistFilter{Type: "bug"}), w.b)
	same(ids(HistFilter{Assignee: "none"}), w.b, w.c, w.d, w.x)
	same(ids(HistFilter{Q: "КИРИЛЛИЦУ"}), w.a) // без учёта регистра, по кириллице
	same(ids(HistFilter{Q: "хвост"}), w.c)
	same(ids(HistFilter{Q: "#" + itoa(w.b)}), w.b)
	same(ids(HistFilter{Q: "нет такой"}))
	h, _ := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{Project: "infra", Type: "bug"})
	if h.Shown != 1 || h.Total != 4 || h.DoneN != 1 || h.DoneSP != 3 || h.UndoneN != 0 {
		t.Fatalf("счётчики отобранного: shown %d total %d done %d/%d", h.Shown, h.Total, h.DoneN, h.DoneSP)
	}
}

func hasInt(a []int64, v int64) bool {
	for _, x := range a {
		if x == v {
			return true
		}
	}
	return false
}

func TestSprintHistoryNavigation(t *testing.T) {
	w := histSetup(t)
	ctx := context.Background()
	// Второй закрытый спринт — «continued»: он старт и закрытие после первого.
	cont, err := w.s.Sprint(ctx, mustSprintID(t, w.s, "Спринт 1 (continued)"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.StartSprint(ctx, cont.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	w.s.now = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local) }
	setStatus(t, w.s, w.c, "done")
	if _, err := w.s.CompleteSprint(ctx, cont.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h1, err := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if err != nil || h1.Prev != nil || h1.Next == nil || h1.Next.ID != cont.ID || len(h1.Closed) != 2 {
		t.Fatalf("первый: %v prev %v next %v", err, h1.Prev, h1.Next)
	}
	h2, err := w.s.SprintHistory(ctx, cont.ID, HistFilter{})
	if err != nil || h2.Next != nil || h2.Prev == nil || h2.Prev.ID != w.sp.ID || h2.Closed[0].ID != cont.ID {
		t.Fatalf("второй: %v prev %v next %v", err, h2.Prev, h2.Next)
	}
	// c теперь сделана во втором, а в первом осталась «не сделано» с хвостом.
	if hasID(h2.Done, w.c) == nil || hasID(h1.Undone, w.c) == nil {
		t.Fatalf("c: второй %v, первый %v", rowIDs(h2.Done), rowIDs(h1.Undone))
	}
	if _, err := w.s.SprintHistory(ctx, 9999, HistFilter{}); err == nil {
		t.Fatal("несуществующий спринт")
	}
	open := mkSprint(t, w.s, "infra", "Открытый", 0)
	if _, err := w.s.SprintHistory(ctx, open.ID, HistFilter{}); err == nil {
		t.Fatal("не закрытый спринт показан как история")
	}
}

func mustSprintID(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM sprints WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestClosedSprintsSearch(t *testing.T) {
	w := histSetup(t)
	ctx := context.Background()
	if _, err := w.s.db.Exec(`UPDATE sprints SET goal = ? WHERE id = ?`, "Релиз ПОИСКА", w.sp.ID); err != nil {
		t.Fatal(err)
	}
	names := func(q string) []string {
		cs, err := w.s.ClosedSprints(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cs {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(""); len(got) != 1 || got[0] != "Спринт 1" {
		t.Fatalf("список: %v", got)
	}
	for _, q := range []string{"спринт 1", "СПРИНТ", "релиз поиска", "кириллицу", "КИРИЛЛИЦУ В ПОИСКЕ", "#" + itoa(w.a), "хвост"} {
		if got := names(q); len(got) != 1 {
			t.Errorf("запрос %q: %v", q, got)
		}
	}
	// Задача, которой в спринте уже нет (переоткрыта), всё равно находит его.
	setStatus(t, w.s, w.b, "todo")
	if got := names("вторая сделанная"); len(got) != 1 {
		t.Errorf("переоткрытая: %v", got)
	}
	for _, q := range []string{"нету", "чужой проект x"} {
		if got := names(q); len(got) != 0 {
			t.Errorf("запрос %q: %v", q, got)
		}
	}
	cs, _ := w.s.ClosedSprints(ctx, "кириллицу")
	if len(cs[0].Hits) != 1 || cs[0].Hits[0].ID != w.a || cs[0].Hit {
		t.Fatalf("находки: %+v", cs[0].Hits)
	}
	cs, _ = w.s.ClosedSprints(ctx, "")
	if s := cs[0]; s.Tasks != 4 || s.Done != 3 || s.DonePoints != 9 || s.Points != 17 {
		t.Fatalf("сводка списка: %+v", s.Sprint)
	}
}

func TestSprintHistoryTailName(t *testing.T) {
	chg := `[{"$":"f","v":"Sprint"},"S1","S2",{"$":"p","a":[{"$":"m","k":"ev.why_sprint_done","a":["S1"]}]}]`
	if got := tailSprintName("ev.chg", chg); got != "S1" {
		t.Errorf("ev.chg: %q", got)
	}
	join := `[{"$":"m","k":"ev.chg","a":` + chg + `},{"$":"m","k":"ev.chg","a":[{"$":"f","v":"State"},"a","b",{"$":"p","a":[]}]}]`
	if got := tailSprintName("ev.join", join); got != "S1" {
		t.Errorf("ev.join: %q", got)
	}
	for _, bad := range []string{`not json`, `[]`, `[{"$":"f","v":"State"},"S1","S2",{"$":"p","a":[]}]`} {
		if got := tailSprintName("ev.chg", bad); got != "" {
			t.Errorf("%q: %q", bad, got)
		}
	}
}
