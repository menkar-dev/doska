//go:build pg && !ui

package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Минимальная сверка бэкендов (полноценный паритет — DOSKA-130): один сценарий на SQLite и на Postgres
// с одинаковыми часами, ответы чтения совпадают побайтно (моменты и даты — строки одного формата, NULL
// там же, булевы, порядок, id).
func TestPGParityOneScenario(t *testing.T) {
	ctx := context.Background()
	clock := func() time.Time { return time.Date(2026, 12, 4, 11, 47, 16, 903_000_000, time.UTC) }
	lite, err := OpenStore(":memory:", 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	freeStandardWorkflow(t, lite)
	defer lite.Close()
	pg, err := openMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	run := func(s *Store) []string {
		s.now = clock
		must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
		pts, val := 3, 4
		a, err := s.Create(ctx, NewTask{Title: "Первая", Project: "infra", Due: "2026-12-10", Start: "2026-12-05",
			Points: &pts, Value: &val, Tags: []string{"db"}, CreateLabels: true, Assignee: "claude-a", Author: "test"})
		must(t, err)
		b, err := s.Create(ctx, NewTask{Title: "Без проекта", Author: "test"})
		must(t, err)
		_, err = s.Comment(ctx, a.ID, "claude-b", "привет, @claude-a")
		must(t, err)
		done := "done"
		_, err = s.Update(ctx, b.ID, Patch{Status: &done, Author: "test"})
		must(t, err)
		sp, err := s.CreateSprint(ctx, SprintInput{Name: ptr("S1"), StartDate: ptr("2026-12-01"), EndDate: ptr("2026-12-14"), Author: "test"})
		must(t, err)
		var out []string
		for _, v := range []any{mustGet(t, s, a.ID), mustGet(t, s, b.ID), mustVal(s.List(ctx, Filter{IncludeArchived: true})), mustVal(sp, nil)} {
			j, err := json.Marshal(v)
			must(t, err)
			out = append(out, string(j))
		}
		feed, _, err := s.Activity(ctx, ActivityFilter{Limit: 50})
		must(t, err)
		j, _ := json.Marshal(feed)
		return append(out, string(j))
	}
	want, got := run(lite), run(pg)
	for i := range want {
		if want[i] != got[i] {
			t.Errorf("ответ %d расходится:\nsqlite:   %s\npostgres: %s", i, want[i], got[i])
		}
	}
}

func mustGet(t *testing.T, s *Store, id int64) *Task {
	t.Helper()
	tk, err := s.Get(context.Background(), id)
	must(t, err)
	return tk
}

func mustVal[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
