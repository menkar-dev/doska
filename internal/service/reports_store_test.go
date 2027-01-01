package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func TestVelocityAndReleaseReport(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("1.0"), Author: "test"})))
	a := store.MkSprint(t, s, "infra", "<b>A</b>", 0)
	x := store.Mk(t, s, "x", func(n *store.NewTask) {
		n.Project = "infra"
		n.Points = store.PtrInt(3)
		n.Sprint = store.Itoa(a.ID)
		n.FixVersion = "1.0"
	})
	store.Mk(t, s, "y", func(n *store.NewTask) {
		n.Project = "infra"
		n.Points = store.PtrInt(5)
		n.Sprint = store.Itoa(a.ID)
		n.FixVersion = "1.0"
	})
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, a.ID, store.SprintInput{Author: "test"})))
	store.SetStatus(t, s, x, "done")
	day = day.AddDate(0, 0, 14)
	store.Must(t, store.ErrOnly(s.CompleteSprint(ctx, a.ID, store.CompleteInput{MoveTo: "backlog", Author: "test"})))
	b := store.MkSprint(t, s, "infra", "B", 0)
	z := store.Mk(t, s, "z", func(n *store.NewTask) { n.Project = "infra"; n.Points = store.PtrInt(5); n.Sprint = store.Itoa(b.ID) })
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, b.ID, store.SprintInput{Author: "test"})))
	store.SetStatus(t, s, z, "done")
	day = day.AddDate(0, 0, 14)
	store.Must(t, store.ErrOnly(s.CompleteSprint(ctx, b.ID, store.CompleteInput{Author: "test"})))

	v, err := New(s).Reports().Velocity(ctx, 0)
	if err != nil || len(v.Sprints) != 2 || v.Sprints[0].Name != "<b>A</b>" || v.Sprints[0].Committed != 8 || v.Sprints[0].Done != 3 ||
		v.Sprints[1].Done != 5 || v.Average != 4 {
		t.Fatalf("velocity: %v %+v", err, v)
	}
	if v, _ := New(s).Reports().Velocity(ctx, 1); len(v.Sprints) != 1 || v.Sprints[0].Name != "B" {
		t.Fatalf("velocity n=1: %+v", v)
	}

	rs, err := New(s).Reports().Releases(ctx, "infra")
	if err != nil || len(rs) != 1 || len(rs[0].Cats) != 2 || rs[0].Cats[0].Category != "done" || rs[0].Cats[0].Points != 3 ||
		rs[0].Cats[0].Pct != 37 || rs[0].Cats[1].Category != "backlog" {
		t.Fatalf("релизы: %v %+v", err, rs)
	}
}

func TestCumulativeFlow(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	a := store.Mk(t, s, "a", func(n *store.NewTask) { n.Project = "infra"; n.Points = store.PtrInt(2) })
	b := store.Mk(t, s, "b", func(n *store.NewTask) { n.Project = "infra"; n.Points = store.PtrInt(3) })
	day = day.AddDate(0, 0, 1)
	store.SetStatus(t, s, a, "in_progress")
	day = day.AddDate(0, 0, 1)
	store.SetStatus(t, s, a, "done")
	store.SetStatus(t, s, b, "cancelled")
	day = day.AddDate(0, 0, 2) // a day without entries inherits the previous one

	f, err := New(s).Reports().Flow(ctx, "infra", 6, "")
	if err != nil || len(f.Days) != 5 { // no data yet six days back
		t.Fatalf("flow: %v %+v", err, f)
	}
	want := []map[string]int{
		{"backlog": 2}, {"backlog": 1, "active": 1}, {"done": 1, "cancelled": 1}, {"done": 1, "cancelled": 1}, {"done": 1, "cancelled": 1},
	}
	for i, d := range f.Days {
		for _, c := range FlowCats {
			if d.Values[c] != want[i][c] {
				t.Fatalf("день %s, %s: %d, ждали %d (%+v)", d.Day, c, d.Values[c], want[i][c], f.Days)
			}
		}
	}
	if f, _ := New(s).Reports().Flow(ctx, "infra", 2, "points"); f.Days[1].Values["done"] != 2 || f.Days[1].Values["cancelled"] != 3 {
		t.Fatalf("flow в SP: %+v", f)
	}
	// filled with the last snapshot before the window
	day = day.AddDate(0, 0, 10)
	if f, _ := New(s).Reports().Flow(ctx, "infra", 3, ""); len(f.Days) != 3 || f.Days[0].Values["done"] != 1 {
		t.Fatalf("наследование до окна: %+v", f)
	}
	for _, bad := range []struct {
		days int
		unit string
	}{{400, ""}, {5, "hours"}} {
		if _, err := New(s).Reports().Flow(ctx, "infra", bad.days, bad.unit); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if _, err := New(s).Reports().Flow(ctx, "nope", 5, ""); !errors.Is(err, i18n.ErrNotFound) {
		t.Fatalf("нет проекта: %v", err)
	}
}
