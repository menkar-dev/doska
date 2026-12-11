package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// firstBlin — спринт вида живого «Первого блина»: 121 сделанная (243 SP), 7 хвостовых по 13 SP,
// объём 334. Состав приведён к виду до заморозки целиком: хвоста в sprint_tasks нет, события
// переноса без ключа (русским текстом), оценка двух хвостовых менялась уже после закрытия.
type firstBlin struct {
	s         *Store
	sp        *Sprint
	tail      []int64
	deleted   int64
	estChange map[int64]int // хвостовая задача → оценка при закрытии
}

func legacyFirstBlin(t *testing.T, withDeleted bool) *firstBlin {
	t.Helper()
	return legacyFirstBlinOn(t, newTestStore(t), withDeleted)
}

func legacyFirstBlinOn(t *testing.T, s *Store, withDeleted bool) *firstBlin {
	t.Helper()
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return day }
	sp := mkSprint(t, s, "infra", "Первый блин", 0)
	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "Первый блин" }
	var done []int64
	for i := 0; i < 121; i++ {
		pts := 2
		if i == 0 {
			pts = 3
		}
		done = append(done, mk(t, s, fmt.Sprintf("сделанная %d", i), in, withPoints(pts)))
	}
	w := &firstBlin{s: s, estChange: map[int64]int{}}
	for i := 0; i < 7; i++ {
		w.tail = append(w.tail, mk(t, s, fmt.Sprintf("хвост %d", i), in, withPoints(13)))
	}
	if withDeleted {
		w.deleted = mk(t, s, "удалённый хвост", in, withPoints(5))
	}
	if _, err := s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range done {
		setStatus(t, s, id, "done")
	}
	day = day.AddDate(0, 0, 4)
	if _, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	// Оценка хвоста после закрытия: у одной задачи событие с ключом, у другой — прежний текст.
	for i, id := range w.tail[:2] {
		w.estChange[id] = 13
		if _, err := s.Update(ctx, id, Patch{Points: ptrInt(5 + i*3), Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if withDeleted {
		if _, err := s.db.Exec(`DELETE FROM tasks WHERE id = ?`, w.deleted); err != nil {
			t.Fatal(err)
		}
	}
	// До заморозки целиком: хвоста в составе не было, а события — без ключа.
	mustExec(t, s.db, `DELETE FROM sprint_tasks WHERE category NOT IN ('done', 'cancelled')`)
	legacyEvents(t, s, w.tail[1])
	w.sp = sp
	return w
}

// legacyEvents переписывает события переноса и изменения оценки в прежний вид — без ключа, русским
// текстом; журнал не даёт менять записи, поэтому они пересоздаются в том же порядке.
func legacyEvents(t *testing.T, s *Store, textEstimate int64) {
	t.Helper()
	type ent struct {
		id, task     int64
		author, at   string
		text         string
		tail, est    bool
		isEstimateOf int64
	}
	rows, err := s.db.Query(`SELECT id, task_id, author, at, text, COALESCE(args, '') FROM entries
		WHERE kind = 'event' AND (args LIKE '%why_sprint_done%' OR args LIKE '%Estimation%') ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var all []ent
	for rows.Next() {
		var e ent
		var args string
		if err := rows.Scan(&e.id, &e.task, &e.author, &e.at, &e.text, &args); err != nil {
			t.Fatal(err)
		}
		e.tail = strings.Contains(args, "why_sprint_done")
		e.est = strings.Contains(args, "Estimation")
		all = append(all, e)
	}
	rows.Close()
	for _, e := range all {
		mustExec(t, s.db, `DELETE FROM entries WHERE id = ?`, e.id)
	}
	for _, e := range all {
		switch {
		case e.tail:
			e.text = "Спринт: Первый блин → бэклог (завершён «Первый блин»)"
			mustExec(t, s.db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', ?, ?, ?)`, e.task, e.author, e.text, e.at)
		case e.est && e.task == textEstimate:
			mustExec(t, s.db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', ?, 'Оценка, SP: 13 → 8', ?)`, e.task, e.author, e.at)
		default:
			mustExec(t, s.db, `INSERT INTO entries(task_id, kind, author, text, at, key, args) SELECT ?, 'event', ?, ?, ?, 'ev.chg',
				'[{"$":"f","v":"Estimation"},"13","8",{"$":"p","a":[]}]'`, e.task, e.author, e.text, e.at)
		}
	}
}

func (w *firstBlin) run(t *testing.T) int {
	t.Helper()
	tx, err := w.s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	n, err := restoreClosedTails(sqlRunner{tx})
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return n
}

func (w *firstBlin) members(t *testing.T) map[int64]string {
	t.Helper()
	rows, err := w.s.db.Query(`SELECT task_id, COALESCE(CAST(points AS TEXT), '-') || '/' || category FROM sprint_tasks WHERE sprint_id = ?`, w.sp.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var v string
		if err := rows.Scan(&id, &v); err != nil {
			t.Fatal(err)
		}
		out[id] = v
	}
	return out
}

func TestRestoreClosedTailsFirstBlin(t *testing.T) {
	w := legacyFirstBlin(t, false)
	ctx := context.Background()
	h, _ := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if h.Sprint.Points != 243 || h.Sprint.Done != 121 {
		t.Fatalf("до миграции: %d/%d SP, %d сделано", h.Sprint.DonePoints, h.Sprint.Points, h.Sprint.Done)
	}
	if n := w.run(t); n != 7 {
		t.Fatalf("добавлено %d, ждали 7", n)
	}
	h, err := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if sp := h.Sprint; sp.DonePoints != 243 || sp.Points != 334 || sp.Done != 121 || sp.Tasks != 128 || h.UndoneN != 7 || h.UndoneSP != 91 {
		t.Fatalf("после миграции: %d из %d SP, %d сделано из %d, не сделано %d/%d", sp.DonePoints, sp.Points, sp.Done, sp.Tasks, h.UndoneN, h.UndoneSP)
	}
	// SP на момент закрытия — «было» из первого изменения оценки после переноса; категория не «закончена».
	for _, id := range w.tail {
		if got := w.members(t)[id]; got != "13/active" && got != "13/backlog" {
			t.Errorf("хвост #%d: %s, ждали 13 SP", id, got)
		}
	}
	// Объём из scope_points и состав совпадают: итоги не удвоились.
	var scope int
	if err := w.s.db.QueryRow(`SELECT scope_points FROM sprints WHERE id = ?`, w.sp.ID).Scan(&scope); err != nil {
		t.Fatal(err)
	}
	if scope != 334 {
		t.Fatalf("scope_points %d", scope)
	}
	// Отчёты: скорость команды и сводка по REST — те же числа.
	v, _ := w.s.Velocity(ctx, 5)
	if len(v.Sprints) != 1 || v.Sprints[0].Done != 243 || v.Sprints[0].Scope != 334 {
		t.Fatalf("скорость: %+v", v.Sprints)
	}
	sp, _ := w.s.Sprint(ctx, w.sp.ID)
	if sp.DonePoints != 243 || sp.Points != 334 || sp.Done != 121 {
		t.Fatalf("Sprint(): %+v", sp)
	}
	tasks, _ := w.s.SprintTasks(ctx, w.sp.ID)
	if len(tasks) != 128 {
		t.Fatalf("задач спринта %d", len(tasks))
	}

	// Повторный запуск ничего не меняет.
	before := w.members(t)
	if n := w.run(t); n != 0 {
		t.Fatalf("повторный запуск добавил %d", n)
	}
	after := w.members(t)
	if len(before) != len(after) {
		t.Fatal("состав изменился")
	}
	for id, v := range before {
		if after[id] != v {
			t.Fatalf("строка #%d изменена: %s → %s", id, v, after[id])
		}
	}
}

func TestRestoreClosedTailsKeepsExistingAndSkipsDeleted(t *testing.T) {
	w := legacyFirstBlin(t, true)
	// Существующая строка не меняется, даже если журнал говорит иное.
	mustExec(t, w.s.db, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (?, ?, 99, 'waiting')`, w.sp.ID, w.tail[3])
	if n := w.run(t); n != 6 {
		t.Fatalf("добавлено %d, ждали 6 (одна уже есть)", n)
	}
	if got := w.members(t)[w.tail[3]]; got != "99/waiting" {
		t.Fatalf("существующая строка изменена: %s", got)
	}
	// Удалённая задача: журнал ушёл вместе с ней, строки нет, миграция не падает.
	if _, ok := w.members(t)[w.deleted]; ok {
		t.Fatal("для удалённой задачи появилась строка")
	}
}

func TestClosedSprintFreezeIncludesTailAtClose(t *testing.T) {
	w := histSetup(t)
	ctx := context.Background()
	var cat string
	var pts *int
	if err := w.s.db.QueryRow(`SELECT category, points FROM sprint_tasks WHERE sprint_id = ? AND task_id = ?`, w.sp.ID, w.c).Scan(&cat, &pts); err != nil {
		t.Fatal(err)
	}
	if cat == "done" || cat == "cancelled" || pts == nil || *pts != 8 {
		t.Fatalf("хвост не заморожен при закрытии: %s %v", cat, pts)
	}
	// SP хвоста потом меняется — состав помнит прежний.
	if _, err := w.s.Update(ctx, w.c, Patch{Points: ptrInt(13), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, _ := w.s.SprintHistory(ctx, w.sp.ID, HistFilter{})
	if r := hasID(h.Undone, w.c); r == nil || *r.Points != 8 || h.Sprint.Points != 17 {
		t.Fatalf("SP хвоста поплыли: %+v %d", r, h.Sprint.Points)
	}
	// JQL: закрытый спринт находит и перенесённую задачу.
	for _, q := range []string{`sprint = "Спринт 1"`, `sprint in closedSprints()`} {
		res, err := w.s.List(ctx, Filter{JQL: q})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tk := range res {
			found = found || tk.ID == w.c
		}
		if !found {
			t.Errorf("%s не нашёл перенесённую задачу", q)
		}
	}
}

// Миграция №30 в списке SQLite: база на версии 29 при открытии получает хвост сама.
func TestRestoreClosedTailsRunsAsMigration(t *testing.T) {
	if testBackendPG {
		skipPG(t, "шаг Postgres — sprint_tails_pg_test.go")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	s, err := openFile(t, path, 7*24*time.Hour, filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	freeStandardWorkflow(t, s)
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	w := legacyFirstBlinOn(t, s, false)
	mustExec(t, s.db, `PRAGMA user_version = 29`)
	s.Close()
	s2, err := openFile(t, path, 7*24*time.Hour, filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	h, err := s2.SprintHistory(context.Background(), w.sp.ID, HistFilter{})
	if err != nil || h.Sprint.Points != 334 || h.Sprint.DonePoints != 243 || h.Sprint.Done != 121 {
		t.Fatalf("после открытия: %v %+v", err, h.Sprint)
	}
	var v int
	if err := s2.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("версия %d, %v", v, err)
	}
}
