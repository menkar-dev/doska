//go:build !prod

package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// firstBlin — спринт вида живого «Первого блина»: 121 сделанная (243 SP), 7 хвостовых по 13 SP,
// объём 334. Состав приведён к виду до заморозки целиком: хвоста в sprint_tasks нет, события
// переноса без ключа (русским текстом), оценка двух хвостовых менялась уже после закрытия.
type firstBlin struct {
	S         *Store
	Sp        *Sprint
	Tail      []int64
	deleted   int64
	estChange map[int64]int // хвостовая задача → оценка при закрытии
}

func LegacyFirstBlin(t *testing.T, withDeleted bool) *firstBlin {
	t.Helper()
	return legacyFirstBlinOn(t, NewTestStore(t), withDeleted)
}

func legacyFirstBlinOn(t *testing.T, s *Store, withDeleted bool) *firstBlin {
	t.Helper()
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	sp := MkSprint(t, s, "infra", "Первый блин", 0)
	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "Первый блин" }
	var done []int64
	for i := 0; i < 121; i++ {
		pts := 2
		if i == 0 {
			pts = 3
		}
		done = append(done, Mk(t, s, fmt.Sprintf("сделанная %d", i), in, WithPoints(pts)))
	}
	w := &firstBlin{S: s, estChange: map[int64]int{}}
	for i := 0; i < 7; i++ {
		w.Tail = append(w.Tail, Mk(t, s, fmt.Sprintf("хвост %d", i), in, WithPoints(13)))
	}
	if withDeleted {
		w.deleted = Mk(t, s, "удалённый хвост", in, WithPoints(5))
	}
	if _, err := s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range done {
		SetStatus(t, s, id, "done")
	}
	day = day.AddDate(0, 0, 4)
	if _, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	// Оценка хвоста после закрытия: у одной задачи событие с ключом, у другой — прежний текст.
	for i, id := range w.Tail[:2] {
		w.estChange[id] = 13
		if _, err := s.Update(ctx, id, Patch{Points: PtrInt(5 + i*3), Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if withDeleted {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, w.deleted); err != nil {
			t.Fatal(err)
		}
	}
	// До заморозки целиком: хвоста в составе не было, а события — без ключа.
	MustExec(t, s.DB, `DELETE FROM sprint_tasks WHERE category NOT IN ('done', 'cancelled')`)
	legacyEvents(t, s, w.Tail[1])
	w.Sp = sp
	return w
}

// legacyEvents переписывает события переноса и изменения оценки в прежний вид — без ключа, русским
// текстом; журнал не даёт менять записи, поэтому они пересоздаются в том же порядке.
func legacyEvents(t *testing.T, s *Store, textEstimate int64) {
	ctx := context.Background()
	t.Helper()
	type ent struct {
		id, task     int64
		author, at   string
		text         string
		tail, est    bool
		isEstimateOf int64
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, task_id, author, at, text, COALESCE(args, '') FROM entries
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
		MustExec(t, s.DB, `DELETE FROM entries WHERE id = ?`, e.id)
	}
	for _, e := range all {
		switch {
		case e.tail:
			e.text = "Спринт: Первый блин → бэклог (завершён «Первый блин»)"
			MustExec(t, s.DB, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', ?, ?, ?)`, e.task, e.author, e.text, e.at)
		case e.est && e.task == textEstimate:
			MustExec(t, s.DB, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', ?, 'Оценка, SP: 13 → 8', ?)`, e.task, e.author, e.at)
		default:
			MustExec(t, s.DB, `INSERT INTO entries(task_id, kind, author, text, at, key, args) SELECT ?, 'event', ?, ?, ?, 'ev.chg',
				'[{"$":"f","v":"Estimation"},"13","8",{"$":"p","a":[]}]'`, e.task, e.author, e.text, e.at)
		}
	}
}

func (w *firstBlin) Run(t *testing.T) int {
	ctx := context.Background()
	t.Helper()
	tx, err := w.S.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	n, err := restoreClosedTails(sqlRunner{ctx, tx})
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return n
}

func (w *firstBlin) Members(t *testing.T) map[int64]string {
	ctx := context.Background()
	t.Helper()
	rows, err := w.S.DB.QueryContext(ctx, `SELECT task_id, COALESCE(CAST(points AS TEXT), '-') || '/' || category FROM sprint_tasks WHERE sprint_id = ?`, w.Sp.ID)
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
