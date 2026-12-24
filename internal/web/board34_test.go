package web

import (
	"context"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestQueueCountsApartFromWork(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	store.WithReady(t, s, "infra", true)
	who := func(a string) func(*store.NewTask) { return func(n *store.NewTask) { n.Assignee = a } }
	v, err := s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("1.0"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	rel := func(n *store.NewTask) { n.FixVersion = "1.0" }
	in := func(n *store.NewTask) { n.Project = "infra" }
	r1 := store.Mk(t, s, "готова 1", in, who(store.Owner()), store.WithStatus("ready"), rel)
	store.Mk(t, s, "готова 2", in, store.WithStatus("ready"), rel)
	w := store.Mk(t, s, "в работе", in, who(store.Owner()), store.WithStatus("in_progress"), rel)
	store.Mk(t, s, "ждёт", in, who(store.Owner()), store.WithStatus("waiting_owner"))
	store.Mk(t, s, "бэклог", in, who(store.Owner()))

	if tk, _ := s.Get(ctx, r1); !tk.Queue || tk.Category != "active" {
		t.Fatalf("задача в ready: queue=%v category=%s", tk.Queue, tk.Category)
	}
	d, err := service.New(s).Reports().Dashboard(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	counts := func(cs []service.DashCountDTO) map[string]int {
		m := map[string]int{}
		for _, c := range cs {
			m[c.Key] = c.N
		}
		return m
	}
	if m := counts(d.MineCounts); m["active"] != 1 || m["queue"] != 1 || m["waiting"] != 1 || m["backlog"] != 1 {
		t.Fatalf("мои счётчики: %+v", d.MineCounts)
	}
	if m := counts(d.BoardCounts); m["active"] != 1 || m["queue"] != 2 || m["waiting"] != 1 || m["backlog"] != 1 {
		t.Fatalf("счётчики доски: %+v", d.BoardCounts)
	}
	if d.Mine[0].ID != w || d.Mine[1].ID != r1 {
		t.Fatalf("сначала в работе, потом готовые: %d, %d", d.Mine[0].ID, d.Mine[1].ID)
	}

	// Cumulative flow: очередь — своей полосой, «в работе» — только начатое.
	f, err := service.New(s).Reports().Flow(ctx, "infra", 1, "")
	if err != nil || len(f.Days) != 1 {
		t.Fatalf("flow: %v %+v", err, f)
	}
	if got := f.Days[0].Values; got["active"] != 1 || got["queue"] != 2 || got["waiting"] != 1 || got["backlog"] != 1 {
		t.Fatalf("срез: %+v", got)
	}
	svg := string(view.FlowSVG(f))
	if !strings.Contains(svg, `class="c-queue"`) || !strings.Contains(svg, `class="c-active"`) {
		t.Fatalf("CFD: %s", svg)
	}
	// Прогресс релиза — тоже.
	rps, err := service.New(s).Reports().Releases(ctx, "infra")
	if err != nil {
		t.Fatal(err)
	}
	for _, rp := range rps {
		if rp.Version.ID != v.ID {
			continue
		}
		got := map[string]int{}
		for _, c := range rp.Cats {
			got[c.Category] = c.Tasks
		}
		if got["active"] != 1 || got["queue"] != 2 {
			t.Fatalf("релиз: %+v", rp.Cats)
		}
	}

	// Флаг сняли — срез пересчитан той же записью: обе снова «в работе».
	store.WithReady(t, s, "infra", false)
	if got := flowAt(t, s, "infra", 1)[0].Values; got["active"] != 3 || got["queue"] != 0 {
		t.Fatalf("без флага: %+v", got)
	}
	if d, _ := service.New(s).Reports().Dashboard(ctx, ""); counts(d.BoardCounts)["active"] != 3 {
		t.Fatalf("без флага, доска: %+v", d.BoardCounts)
	}
}

func TestDashboardPageShowsQueueCounters(t *testing.T) {
	s := store.NewTestStore(t)
	store.WithReady(t, s, "infra", true)
	store.Mk(t, s, "готова", store.WithStatus("ready"))
	store.Mk(t, s, "в работе", store.WithStatus("in_progress"))
	h, err := newEnrollingHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	body := string(call(t, srv, "GET", "/dashboard", nil, 200))
	if !regexp.MustCompile(`data-k="active">[^<]*<b>1</b>`).MatchString(body) || !regexp.MustCompile(`data-k="queue">[^<]*<b>1</b>`).MatchString(body) {
		t.Fatalf("дашборд без счётчиков: %s", body)
	}
	rep := string(call(t, srv, "GET", "/reports?project=infra", nil, 200))
	if !strings.Contains(rep, `class="k c-queue"`) {
		t.Fatal("в легенде CFD нет полосы очереди")
	}
}
