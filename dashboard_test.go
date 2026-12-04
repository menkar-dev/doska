package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDashboard(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return day }
	for _, k := range []string{"web", "ops"} {
		must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: k, Author: "test"})))
	}
	in := func(p string) func(*NewTask) { return func(n *NewTask) { n.Project = p } }
	who := func(a string) func(*NewTask) { return func(n *NewTask) { n.Assignee = a } }
	a := mk(t, s, "<em>моя в работе</em>", in("infra"), who(owner), withStatus("in_progress"))
	b := mk(t, s, "моя в бэклоге", in("infra"), who(owner), func(n *NewTask) { n.Priority = "P0" })
	c := mk(t, s, "ждёт мою", in("infra"), who("claude-a"), func(n *NewTask) { n.BlockedBy = []int64{a} })
	w := mk(t, s, "ждёт владельца", in("infra"), who("claude-a"), withStatus("waiting_owner"))
	mk(t, s, "моя готовая", in("infra"), who(owner), withStatus("done"))
	arch := mk(t, s, "в архиве", in("web"), who(owner))
	must(t, errOnly(s.ArchiveProject(ctx, "web", true, "test")))
	sp := mkSprint(t, s, "infra", "Идущий", 0)
	must(t, errOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	mkSprint(t, s, "ops", "Будущий", 0)
	must(t, errOnly(s.CreateVersion(ctx, "infra", VersionInput{Name: ptr("2.0"), ReleaseDate: ptr("2026-12-20"), Author: "test"})))
	must(t, errOnly(s.CreateVersion(ctx, "infra", VersionInput{Name: ptr("1.5"), ReleaseDate: ptr("2026-12-10"), Author: "test"})))
	must(t, errOnly(s.CreateVersion(ctx, "ops", VersionInput{Name: ptr("x"), Author: "test"})))

	d, err := s.Dashboard(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	ids := func(ts []*Task) (out []int64) {
		for _, t := range ts {
			out = append(out, t.ID)
		}
		return
	}
	if d.Who != owner || d.MineTotal != 2 || len(d.Mine) != 2 || d.Mine[0].ID != a || d.Mine[1].ID != b {
		t.Fatalf("мои: %+v %v", d, ids(d.Mine))
	}
	for _, x := range d.Mine {
		if x.ID == arch {
			t.Fatal("задача архивного проекта в моих")
		}
	}
	if len(d.WaitingOnMe) != 2 || d.WaitingOnMe[0].Task.ID != w || d.WaitingOnMe[1].Task.ID != c || d.WaitingOnMe[1].Reason != "waits for INF-1" {
		t.Fatalf("ждут меня: %+v", d.WaitingOnMe)
	}
	if len(d.Blockers) != 1 || d.Blockers[0].Task.ID != a || len(d.Blockers[0].Blocked) != 1 || d.Blockers[0].Blocked[0] != c {
		t.Fatalf("блокеры: %+v", d.Blockers)
	}
	if len(d.Sprints) != 1 || d.Sprints[0].ID != sp.ID {
		t.Fatalf("спринты: %+v", d.Sprints)
	}
	if len(d.Releases) != 2 || d.Releases[0].Name != "1.5" || d.Releases[1].Name != "x" {
		t.Fatalf("релизы: %+v", d.Releases)
	}

	// Агент: свои задачи, владельца в «ждут» нет.
	d, err = s.Dashboard(ctx, "claude-a")
	if err != nil || d.MineTotal != 2 || len(d.WaitingOnMe) != 0 {
		t.Fatalf("агент: %v %+v", err, d)
	}
	// Закрыл блокер — никто не ждёт и блокеров нет.
	setStatus(t, s, a, "done")
	if d, _ := s.Dashboard(ctx, "me"); len(d.Blockers) != 0 || len(d.WaitingOnMe) != 1 {
		t.Fatalf("после закрытия блокера: %+v", d)
	}
	for _, bad := range []string{"agents", "none"} {
		if _, err := s.Dashboard(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

func TestDashboardOverRESTMCPAndUI(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	a := mk(t, s, "<em>моя</em>", func(n *NewTask) { n.Project = "infra"; n.Assignee = owner })
	mk(t, s, "чужая <b>ждёт</b>", func(n *NewTask) { n.Project = "infra"; n.Assignee = "claude-a"; n.BlockedBy = []int64{a} })
	must(t, errOnly(s.CreateVersion(ctx, "infra", VersionInput{Name: ptr("<i>r</i>"), Author: "test"})))
	h, err := newHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	if out := string(call(t, srv, "GET", "/api/dashboard", nil, 200)); !strings.Contains(out, `"mine_total": 1`) && !strings.Contains(out, `"mine_total":1`) {
		t.Fatalf("REST: %s", out)
	}
	call(t, srv, "GET", "/api/dashboard?assignee=agents", nil, 400)
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_dashboard", "arguments": map[string]any{"assignee": "claude-a"}}))
	if isErr || !strings.Contains(txt, `"who": "claude-a"`) || !strings.Contains(txt, `"mine_total": 1`) {
		t.Fatalf("get_dashboard: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_dashboard", "arguments": map[string]any{}}))
	if isErr || !strings.Contains(txt, `"reason": "waits for INF-1"`) || !strings.Contains(txt, `"blocks": [`) {
		t.Fatalf("get_dashboard владельца: %s", txt)
	}

	page := string(call(t, srv, "GET", "/dashboard", nil, 200))
	for _, want := range []string{"My issues", "&lt;em&gt;моя&lt;/em&gt;", "чужая &lt;b&gt;ждёт&lt;/b&gt;", "holds 1", "&lt;i&gt;r&lt;/i&gt;"} {
		if !strings.Contains(page, want) {
			t.Fatalf("дашборд без %q", want)
		}
	}
	if strings.Contains(page, "<em>моя") || strings.Contains(page, "<i>r</i>") {
		t.Fatal("дашборд не экранирует")
	}
	page = string(call(t, srv, "GET", "/dashboard?assignee="+url.QueryEscape(`"><script>`), nil, 200))
	if strings.Contains(page, `"><script>`) {
		t.Fatal("имя исполнителя не экранировано")
	}
	call(t, srv, "GET", "/dashboard?assignee=none", nil, 400)
}
