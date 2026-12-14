package view

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestVelocityAndReleaseReport(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("1.0"), Author: "test"})))
	// Спринт A: обещано 8, сделано 3; спринт B: обещано 5, сделано 5.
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

	v, err := VelocityOf(ctx, service.New(s).Sprints(), 0)
	if err != nil || len(v.Sprints) != 2 || v.Sprints[0].Name != "<b>A</b>" || v.Sprints[0].Committed != 8 || v.Sprints[0].Done != 3 ||
		v.Sprints[1].Done != 5 || v.Average != 4 {
		t.Fatalf("velocity: %v %+v", err, v)
	}
	if v, _ := VelocityOf(ctx, service.New(s).Sprints(), 1); len(v.Sprints) != 1 || v.Sprints[0].Name != "B" {
		t.Fatalf("velocity n=1: %+v", v)
	}
	svg := string(VelocitySVG(v))
	if !strings.Contains(svg, "&lt;b&gt;A&lt;/b&gt;") || strings.Contains(svg, "<b>") {
		t.Fatalf("velocity SVG не экранирует имя: %s", svg)
	}

	rs, err := ReleaseReport(ctx, s, service.New(s), "infra")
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
	day = day.AddDate(0, 0, 2) // день без записей наследует предыдущий

	f, err := FlowOf(ctx, s, service.New(s), "infra", 6, "")
	if err != nil || len(f.Days) != 5 { // шестой день назад — данных ещё нет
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
	if f, _ := FlowOf(ctx, s, service.New(s), "infra", 2, "points"); f.Days[1].Values["done"] != 2 || f.Days[1].Values["cancelled"] != 3 {
		t.Fatalf("flow в SP: %+v", f)
	}
	// Окно позже всех срезов — заполняется последним срезом до окна.
	day = day.AddDate(0, 0, 10)
	if f, _ := FlowOf(ctx, s, service.New(s), "infra", 3, ""); len(f.Days) != 3 || f.Days[0].Values["done"] != 1 {
		t.Fatalf("наследование до окна: %+v", f)
	}
	if !strings.Contains(string(FlowSVG(f)), `class="c-done"`) {
		t.Fatal("CFD SVG")
	}
	for _, bad := range []struct {
		days int
		unit string
	}{{400, ""}, {5, "hours"}} {
		if _, err := FlowOf(ctx, s, service.New(s), "infra", bad.days, bad.unit); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if _, err := FlowOf(ctx, s, service.New(s), "nope", 5, ""); !errors.Is(err, i18n.ErrNotFound) {
		t.Fatalf("нет проекта: %v", err)
	}
}

func TestMigration13BackfillsFlow(t *testing.T) {
	store.SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v12.db")
	db := store.MigrateTo(t, path, 12)
	now := time.Now().UTC()
	stamp := func(d int) string { return now.AddDate(0, 0, -d).Format(store.TimeLayout) }
	store.MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 5)`)
	store.MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, points, done_at) VALUES
		(1, 'давняя готовая', 'done', 'p', 'ia', ?, 'x', 1, 2, ?),
		(2, 'открытая', 'todo', 'p', 'ib', ?, 'x', 2, 3, NULL)`, stamp(5), stamp(3), stamp(4))
	db.Close()
	s, err := store.OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v12 → v13: %v", err)
	}
	defer s.Close()
	snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v12-*.db"))
	if len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	f, err := FlowOf(context.Background(), s, service.New(s), "p", 6, "")
	if err != nil || len(f.Days) != 6 {
		t.Fatalf("flow: %v %+v", err, f)
	}
	// 5 дней назад: готовая ещё «в работе»; 4 — плюс открытая; 3 — готовая готова.
	if d := f.Days[0]; !d.Approx || d.Values["active"] != 1 || d.Values["backlog"] != 0 {
		t.Fatalf("−5: %+v", d)
	}
	if d := f.Days[1]; d.Values["active"] != 1 || d.Values["backlog"] != 1 {
		t.Fatalf("−4: %+v", d)
	}
	if d := f.Days[2]; d.Values["done"] != 1 || d.Values["backlog"] != 1 {
		t.Fatalf("−3: %+v", d)
	}
	if d := f.Days[5]; d.Approx || d.Values["done"] != 1 || d.Values["backlog"] != 1 {
		t.Fatalf("сегодня — точный срез: %+v", d)
	}
}
