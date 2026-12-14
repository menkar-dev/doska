//go:build pg && !ui

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

// Минимальная сверка бэкендов: один сценарий на SQLite и на Postgres с одинаковыми часами, ответы
// чтения совпадают побайтно.
func TestPGParityOneScenario(t *testing.T) {
	ctx := context.Background()
	clock := func() time.Time { return time.Date(2026, 12, 4, 11, 47, 16, 903_000_000, time.UTC) }
	lite, err := OpenStore(":memory:", 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	FreeStandardWorkflow(t, lite)
	defer lite.Close()
	pg, err := OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	run := func(s *Store) []string {
		s.Now = clock
		Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
		pts, val := 3, 4
		a, err := s.Create(ctx, NewTask{Title: "Первая", Project: "infra", Due: "2026-12-10", Start: "2026-12-05",
			Points: &pts, Value: &val, Tags: []string{"db"}, CreateLabels: true, Assignee: "claude-a", Author: "test"})
		Must(t, err)
		b, err := s.Create(ctx, NewTask{Title: "Без проекта", Author: "test"})
		Must(t, err)
		_, err = s.Comment(ctx, a.ID, "claude-b", "привет, @claude-a")
		Must(t, err)
		done := "done"
		_, err = s.Update(ctx, b.ID, Patch{Status: &done, Author: "test"})
		Must(t, err)
		sp, err := s.CreateSprint(ctx, SprintInput{Name: Ptr("S1"), StartDate: Ptr("2026-12-01"), EndDate: Ptr("2026-12-14"), Author: "test"})
		Must(t, err)
		var out []string
		for _, v := range []any{mustGet(t, s, a.ID), mustGet(t, s, b.ID), MustVal(s.List(ctx, Filter{IncludeArchived: true})), MustVal(sp, nil)} {
			j, err := json.Marshal(plain(reflect.ValueOf(v)))
			Must(t, err)
			out = append(out, string(j))
		}
		feed, _, err := s.Activity(ctx, ActivityFilter{Limit: 50})
		Must(t, err)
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
	Must(t, err)
	return tk
}

// plain разворачивает значение в карту/срез/скаляры: модели задач не кодируются в JSON (кодирует DTO в service), а сравнить
// две базы надо по всем их полям.
func plain(v reflect.Value) any {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return plain(v.Elem())
	case reflect.Struct:
		m := map[string]any{}
		for i := 0; i < v.NumField(); i++ {
			if f := v.Type().Field(i); f.IsExported() {
				m[f.Name] = plain(v.Field(i))
			}
		}
		return m
	case reflect.Slice:
		if v.IsNil() {
			return nil
		}
		out := make([]any, v.Len())
		for i := range out {
			out[i] = plain(v.Index(i))
		}
		return out
	case reflect.Map:
		m := map[string]any{}
		for _, k := range v.MapKeys() {
			m[fmt.Sprint(k.Interface())] = plain(v.MapIndex(k))
		}
		return m
	}
	return v.Interface()
}
