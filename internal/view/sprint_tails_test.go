package view

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func hasHistRow(rows []*service.HistRow, id int64) *service.HistRow {
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func TestRestoreClosedTailsFirstBlin(t *testing.T) {
	w := store.LegacyFirstBlin(t, false)
	ctx := context.Background()
	h, _ := service.New(w.S).Sprints().History(ctx, w.Sp.ID, service.HistFilter{})
	if h.Sprint.Points != 243 || h.Sprint.Done != 121 {
		t.Fatalf("до миграции: %d/%d SP, %d сделано", h.Sprint.DonePoints, h.Sprint.Points, h.Sprint.Done)
	}
	if n := w.Run(t); n != 7 {
		t.Fatalf("добавлено %d, ждали 7", n)
	}
	h, err := service.New(w.S).Sprints().History(ctx, w.Sp.ID, service.HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if sp := h.Sprint; sp.DonePoints != 243 || sp.Points != 334 || sp.Done != 121 || sp.Tasks != 128 || h.UndoneN != 7 || h.UndoneSP != 91 {
		t.Fatalf("после миграции: %d из %d SP, %d сделано из %d, не сделано %d/%d", sp.DonePoints, sp.Points, sp.Done, sp.Tasks, h.UndoneN, h.UndoneSP)
	}
	// SP на момент закрытия — «было» из первого изменения оценки после переноса; категория не «закончена».
	for _, id := range w.Tail {
		if got := w.Members(t)[id]; got != "13/active" && got != "13/backlog" {
			t.Errorf("хвост #%d: %s, ждали 13 SP", id, got)
		}
	}
	// Объём из scope_points и состав совпадают: итоги не удвоились.
	var scope int
	if err := w.S.DB.QueryRow(`SELECT scope_points FROM sprints WHERE id = ?`, w.Sp.ID).Scan(&scope); err != nil {
		t.Fatal(err)
	}
	if scope != 334 {
		t.Fatalf("scope_points %d", scope)
	}
	// Отчёты: скорость команды и сводка по REST — те же числа.
	v, _ := VelocityOf(ctx, service.New(w.S).Sprints(), 5)
	if len(v.Sprints) != 1 || v.Sprints[0].Done != 243 || v.Sprints[0].Scope != 334 {
		t.Fatalf("скорость: %+v", v.Sprints)
	}
	sp, _ := w.S.Sprint(ctx, w.Sp.ID)
	if sp.DonePoints != 243 || sp.Points != 334 || sp.Done != 121 {
		t.Fatalf("Sprint(): %+v", sp)
	}
	tasks, _ := w.S.SprintTasks(ctx, w.Sp.ID)
	if len(tasks) != 128 {
		t.Fatalf("задач спринта %d", len(tasks))
	}

	// Повторный запуск ничего не меняет.
	before := w.Members(t)
	if n := w.Run(t); n != 0 {
		t.Fatalf("повторный запуск добавил %d", n)
	}
	after := w.Members(t)
	if len(before) != len(after) {
		t.Fatal("состав изменился")
	}
	for id, v := range before {
		if after[id] != v {
			t.Fatalf("строка #%d изменена: %s → %s", id, v, after[id])
		}
	}
}

func TestClosedSprintFreezeIncludesTailAtClose(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	var cat string
	var pts *int
	if err := w.S.DB.QueryRow(`SELECT category, points FROM sprint_tasks WHERE sprint_id = ? AND task_id = ?`, w.Sp.ID, w.C).Scan(&cat, &pts); err != nil {
		t.Fatal(err)
	}
	if cat == "done" || cat == "cancelled" || pts == nil || *pts != 8 {
		t.Fatalf("хвост не заморожен при закрытии: %s %v", cat, pts)
	}
	// SP хвоста потом меняется — состав помнит прежний.
	if _, err := w.S.Update(ctx, w.C, store.Patch{Points: store.PtrInt(13), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, _ := service.New(w.S).Sprints().History(ctx, w.Sp.ID, service.HistFilter{})
	if r := hasHistRow(h.Undone, w.C); r == nil || *r.Points != 8 || h.Sprint.Points != 17 {
		t.Fatalf("SP хвоста поплыли: %+v %d", r, h.Sprint.Points)
	}
	// JQL: закрытый спринт находит и перенесённую задачу.
	for _, q := range []string{`sprint = "Спринт 1"`, `sprint in closedSprints()`} {
		res, err := w.S.List(ctx, store.Filter{JQL: q})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tk := range res {
			found = found || tk.ID == w.C
		}
		if !found {
			t.Errorf("%s не нашёл перенесённую задачу", q)
		}
	}
}
