package service

import (
	"context"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

func HasID(rows []*HistRow, id int64) *HistRow {
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func rowIDs(rows []*HistRow) []int64 {
	var out []int64
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func TestSprintHistoryFrozenComposition(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	h, err := New(w.S).Sprints().History(ctx, w.Sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Done) != 3 || HasID(h.Done, w.A) == nil || HasID(h.Done, w.B) == nil || HasID(h.Done, w.X) == nil {
		t.Fatalf("сделано: %v", rowIDs(h.Done))
	}
	// Хвост заморожен вместе с составом, отменённая — в «не сделано», но не в счёте.
	c := HasID(h.Undone, w.C)
	if c == nil || !c.Open || c.Task.SprintName != "Спринт 1 (continued)" {
		t.Fatalf("хвост: %+v", c)
	}
	if d := HasID(h.Undone, w.D); d == nil || !d.Cancel {
		t.Fatalf("отменённая: %v", rowIDs(h.Undone))
	}
	sp := h.Sprint
	if sp.Tasks != 4 || sp.Done != 3 || sp.Points != 17 || sp.DonePoints != 9 || h.DoneN != 3 || h.DoneSP != 9 || h.UndoneN != 1 || h.UndoneSP != 8 {
		t.Fatalf("сводка: %+v done %d/%d undone %d/%d", sp, h.DoneN, h.DoneSP, h.UndoneN, h.UndoneSP)
	}

	// Задачи меняются после закрытия: переоткрытая и пересчитанная не переписывают историю.
	store.SetStatus(t, w.S, w.B, "todo")
	if _, err := w.S.Update(ctx, w.A, store.Patch{Title: store.Ptr("Новое название"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.S.Update(ctx, w.C, store.Patch{Points: store.PtrInt(13), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err = New(w.S).Sprints().History(ctx, w.Sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	b := HasID(h.Done, w.B)
	if b == nil || b.Points == nil || *b.Points != 3 || b.Task.Category == "done" {
		t.Fatalf("переоткрытая b: %+v", b)
	}
	if h.Sprint.DonePoints != 9 || h.Sprint.Done != 3 {
		t.Fatalf("сводка поплыла: %+v", h.Sprint)
	}
	if a := HasID(h.Done, w.A); a == nil || a.Points == nil || *a.Points != 5 || a.Task.Title != "Новое название" {
		t.Fatalf("a: %+v", a)
	}
}

func TestSprintHistoryDeletedTask(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	if _, err := w.S.DB.Exec(`DELETE FROM tasks WHERE id = ?`, w.A); err != nil {
		t.Fatal(err)
	}
	h, err := New(w.S).Sprints().History(ctx, w.Sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	r := HasID(h.Done, w.A)
	if r == nil || r.Task != nil || r.Points == nil || *r.Points != 5 {
		t.Fatalf("удалённая задача должна остаться строкой со своими SP: %+v", r)
	}
	if h.Sprint.DonePoints != 9 {
		t.Fatalf("SP удалённой не потерялись: %+v", h.Sprint)
	}
	// Под отбором строки без задачи нет: ответить на него она не может.
	h, err = New(w.S).Sprints().History(ctx, w.Sp.ID, HistFilter{Project: "infra"})
	if err != nil || HasID(h.Done, w.A) != nil {
		t.Fatalf("отбор оставил удалённую: %v %v", err, rowIDs(h.Done))
	}
}

func TestSprintHistoryVisibility(t *testing.T) {
	w := store.HistSetup(t)
	viewer := store.WithPrincipal(context.Background(), &store.Principal{UserID: 99, Name: "v", Roles: map[string]string{"infra": store.RoleViewer}})
	if _, err := w.S.DB.Exec(`DELETE FROM tasks WHERE id = ?`, w.B); err != nil {
		t.Fatal(err)
	}
	h, err := New(w.S).Sprints().History(viewer, w.Sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{w.X, w.B} { // чужой проект и удалённая (проект неизвестен)
		if HasID(h.Done, id) != nil || HasID(h.Undone, id) != nil {
			t.Fatalf("задача #%d видна без доступа", id)
		}
	}
	if h.Sprint.Tasks != 2 || h.Sprint.Done != 1 || h.Sprint.DonePoints != 5 || h.Total != 2 {
		t.Fatalf("счётчики считают скрытое: %+v total %d", h.Sprint, h.Total)
	}
	if HasID(h.Undone, w.C) == nil {
		t.Fatalf("хвост проекта с доступом пропал: %v", rowIDs(h.Undone))
	}
	// Поиск по чужому названию не находит ни задачу, ни спринт по ней.
	cs, err := New(w.S).Sprints().ClosedList(viewer, "Чужой проект")
	if err != nil || len(cs) != 0 {
		t.Fatalf("поиск нашёл скрытое: %v %d", err, len(cs))
	}
}

func TestSprintHistoryFilters(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	ids := func(f HistFilter) []int64 {
		h, err := New(w.S).Sprints().History(ctx, w.Sp.ID, f)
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
	same(ids(HistFilter{Project: "other"}), w.X)
	same(ids(HistFilter{Assignee: "alice"}), w.A)
	same(ids(HistFilter{Type: "bug"}), w.B)
	same(ids(HistFilter{Assignee: "none"}), w.B, w.C, w.D, w.X)
	same(ids(HistFilter{Q: "КИРИЛЛИЦУ"}), w.A) // без учёта регистра, по кириллице
	same(ids(HistFilter{Q: "хвост"}), w.C)
	same(ids(HistFilter{Q: "#" + store.Itoa(w.B)}), w.B)
	same(ids(HistFilter{Q: "нет такой"}))
	h, _ := New(w.S).Sprints().History(ctx, w.Sp.ID, HistFilter{Project: "infra", Type: "bug"})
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
	w := store.HistSetup(t)
	ctx := context.Background()
	// Второй закрытый спринт — «continued»: он старт и закрытие после первого.
	cont, err := w.S.Sprint(ctx, store.MustSprintID(t, w.S, "Спринт 1 (continued)"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.S.StartSprint(ctx, cont.ID, store.SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	w.S.Now = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local) }
	store.SetStatus(t, w.S, w.C, "done")
	if _, err := w.S.CompleteSprint(ctx, cont.ID, store.CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h1, err := New(w.S).Sprints().History(ctx, w.Sp.ID, HistFilter{})
	if err != nil || h1.Prev != nil || h1.Next == nil || h1.Next.ID != cont.ID || len(h1.Closed) != 2 {
		t.Fatalf("первый: %v prev %v next %v", err, h1.Prev, h1.Next)
	}
	h2, err := New(w.S).Sprints().History(ctx, cont.ID, HistFilter{})
	if err != nil || h2.Next != nil || h2.Prev == nil || h2.Prev.ID != w.Sp.ID || h2.Closed[0].ID != cont.ID {
		t.Fatalf("второй: %v prev %v next %v", err, h2.Prev, h2.Next)
	}
	// c теперь сделана во втором, а в первом осталась «не сделано» с хвостом.
	if HasID(h2.Done, w.C) == nil || HasID(h1.Undone, w.C) == nil {
		t.Fatalf("c: второй %v, первый %v", rowIDs(h2.Done), rowIDs(h1.Undone))
	}
	if _, err := New(w.S).Sprints().History(ctx, 9999, HistFilter{}); err == nil {
		t.Fatal("несуществующий спринт")
	}
	open := store.MkSprint(t, w.S, "infra", "Открытый", 0)
	if _, err := New(w.S).Sprints().History(ctx, open.ID, HistFilter{}); err == nil {
		t.Fatal("не закрытый спринт показан как история")
	}
}

func TestClosedSprintsSearch(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	if _, err := w.S.DB.Exec(`UPDATE sprints SET goal = ? WHERE id = ?`, "Релиз ПОИСКА", w.Sp.ID); err != nil {
		t.Fatal(err)
	}
	names := func(q string) []string {
		cs, err := New(w.S).Sprints().ClosedList(ctx, q)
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
	for _, q := range []string{"спринт 1", "СПРИНТ", "релиз поиска", "кириллицу", "КИРИЛЛИЦУ В ПОИСКЕ", "#" + store.Itoa(w.A), "хвост"} {
		if got := names(q); len(got) != 1 {
			t.Errorf("запрос %q: %v", q, got)
		}
	}
	// Задача, которой в спринте уже нет (переоткрыта), всё равно находит его.
	store.SetStatus(t, w.S, w.B, "todo")
	if got := names("вторая сделанная"); len(got) != 1 {
		t.Errorf("переоткрытая: %v", got)
	}
	// Отменённая задача находится тоже.
	if got := names("отменённая"); len(got) != 1 {
		t.Errorf("отменённая: %v", got)
	}
	for _, q := range []string{"нету", "чужой проект x"} {
		if got := names(q); len(got) != 0 {
			t.Errorf("запрос %q: %v", q, got)
		}
	}
	cs, _ := New(w.S).Sprints().ClosedList(ctx, "кириллицу")
	if len(cs[0].Hits) != 1 || cs[0].Hits[0].Task.ID != w.A || cs[0].Hit {
		t.Fatalf("находки: %+v", cs[0].Hits)
	}
	cs, _ = New(w.S).Sprints().ClosedList(ctx, "")
	if s := cs[0]; s.Tasks != 4 || s.Done != 3 || s.DonePoints != 9 || s.Points != 17 {
		t.Fatalf("сводка списка: %+v", s.SprintDTO)
	}
}
