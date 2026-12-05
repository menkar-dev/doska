package main

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

// statusWF — процесс с очередью, ревью, двумя «ждёт» и двумя активными.
func statusWF(t *testing.T, s *Store, project string) {
	t.Helper()
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, WorkflowInput{Name: "Статус " + project, Author: "test", Statuses: []WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog"},
		{Key: "ready", Label: "Ready", Category: "active", Queue: true},
		{Key: "in_progress", Label: "In Progress", Category: "active"},
		{Key: "testing", Label: "Verification", Category: "active"}, // не «Testing»: совпадение подписей с qa — баг DOSKA-156
		{Key: "review", Label: "Review", Category: "active"},
		{Key: "waiting_owner", Label: "Wait owner", Category: "waiting", WaitsOwner: true},
		{Key: "waiting_device", Label: "Wait device", Category: "waiting"},
		{Key: "done", Label: "Done", Category: "done"},
		{Key: "cancelled", Label: "Cancelled", Category: "cancelled"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: project, WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

func statusTotal(t *testing.T, s *Store, href string) int {
	t.Helper()
	u, err := url.Parse(href)
	if err != nil || u.Path != "/search" {
		t.Fatalf("ссылка %q: %v", href, err)
	}
	res, err := s.Search(context.Background(), SearchInput{JQL: u.Query().Get("jql")})
	if err != nil {
		t.Fatalf("поиск по %q: %v", href, err)
	}
	return res.Total
}

// DOSKA-19 r7 B1: давность — по реальному событию смены статуса, а не по created_at.
func TestStatusSinceUsesStatusEvents(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	in := func(n *NewTask) { n.Project = "w" }
	older := mk(t, s, "давно", in, withStatus("in_progress"))
	clock = clock.Add(48 * time.Hour)
	newer := mk(t, s, "недавно", in, withStatus("in_progress"))
	moved := clock
	clock = clock.Add(24 * time.Hour)
	rep, err := s.Status(ctx, "w", "")
	if err != nil {
		t.Fatal(err)
	}
	var l StatusList
	for _, x := range rep.Lists {
		if x.Key == "progress" {
			l = x
		}
	}
	if len(l.Rows) != 2 || l.Rows[0].ID != older || l.Rows[1].ID != newer {
		t.Fatalf("порядок «давно стоящие сверху»: %+v", l.Rows)
	}
	if l.Rows[0].AgeHours != 72 || l.Rows[1].AgeHours != 24 || l.Rows[1].Age != "24 h" || l.Rows[0].Age != "3 d" {
		t.Errorf("возраст: %+v", l.Rows)
	}
	if l.Rows[1].Since != moved.Format(timeLayout) {
		t.Errorf("Since %q, ждали момент перевода %q", l.Rows[1].Since, moved.Format(timeLayout))
	}
	// Переведённая позже задача берёт время последней смены, а не первой.
	clock = clock.Add(24 * time.Hour)
	back := "testing"
	if _, err := s.Update(ctx, older, Patch{Status: &back, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	rep, _ = s.Status(ctx, "w", "")
	for _, x := range rep.Lists {
		if x.Key == "progress" && (x.Rows[len(x.Rows)-1].ID != older || x.Rows[len(x.Rows)-1].AgeHours != 0) {
			t.Errorf("после повторной смены: %+v", x.Rows)
		}
	}
}

// DOSKA-19 r7 S1: метка не растворяет эпики; N12: эпики по номеру.
func TestStatusLabelKeepsEpics(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	in := func(n *NewTask) { n.Project = "w" }
	var epics []int64
	for i := 0; i < 3; i++ {
		epics = append(epics, mk(t, s, "Эпик", in, func(n *NewTask) { n.Type = "epic" }))
	}
	lab := func(n *NewTask) { n.Tags = []string{"ios"}; n.CreateLabels = true }
	for _, e := range epics[1:] {
		e := e
		mk(t, s, "ребёнок", in, lab, func(n *NewTask) { n.Parent = e })
	}
	rep, err := s.Status(ctx, "", "ios")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Epics) != 2 || rep.Epics[0].Key == "none" || rep.Epics[0].Total != 1 {
		t.Fatalf("эпики при метке: %+v", rep.Epics)
	}
	if len(rep.Matrix.Rows) != 2 || rep.Matrix.Rows[0].Handle == "" {
		t.Fatalf("матрица при метке: %+v", rep.Matrix.Rows)
	}
	for _, g := range rep.Epics {
		if got := statusTotal(t, s, g.Href); got != g.Total {
			t.Errorf("эпик %s: %d, поиск %d", g.Handle, g.Total, got)
		}
	}
}

func TestEpicLessNumeric(t *testing.T) {
	if !epicLess("e18", "DOSKA-18", "e100", "DOSKA-100") || epicLess("e100", "DOSKA-100", "e18", "DOSKA-18") {
		t.Error("DOSKA-18 должен идти раньше DOSKA-100")
	}
}

// DOSKA-19 r7 S2: задача со статусом вне собранных процессов не пропадает.
func TestStatusKeepsTasksOfUncollectedWorkflows(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	loose := mk(t, s, "без проекта", withStatus("in_progress"))
	inInfra := mk(t, s, "в infra", func(n *NewTask) { n.Project = "infra" }, withStatus("waiting_owner"))
	_ = loose
	_ = inInfra
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	sum := func(r *StatusReport) (n int) {
		for _, c := range r.Counters {
			if !c.Marker {
				n += c.N
			}
		}
		return
	}
	rep, err := s.Status(ctx, "", "")
	if err != nil || rep.Total != 1 || sum(rep) != 1 {
		t.Fatalf("без проекта: total %d, сумма %d, %v", rep.Total, sum(rep), err)
	}
	rep, err = s.Status(ctx, "infra", "")
	if err != nil || rep.Total != 1 || sum(rep) != 1 {
		t.Fatalf("архивный проект: total %d, сумма %d, %v", rep.Total, sum(rep), err)
	}
	for _, c := range rep.Counters {
		if c.N > 0 && statusTotal(t, s, c.Href) != c.N {
			t.Errorf("%s: %d, поиск %d", c.Label, c.N, statusTotal(t, s, c.Href))
		}
	}
}

// DOSKA-19 r7 S3: число рядом со ссылкой равно выдаче поиска по этой ссылке.
func TestStatusNumbersMatchTheirSearch(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	in := func(n *NewTask) { n.Project = "w" }
	child := func(p int64) func(*NewTask) { return func(n *NewTask) { n.Parent = p } }
	ep := mk(t, s, "Эпик", in, func(n *NewTask) { n.Type = "epic" })
	story := mk(t, s, "История", in, func(n *NewTask) { n.Type = "story" }, child(ep), withStatus("in_progress"))
	mk(t, s, "подзадача истории", in, func(n *NewTask) { n.Type = "subtask" }, child(story), withStatus("testing"))
	mk(t, s, "ребёнок ревью", in, child(ep), withStatus("review"))
	mk(t, s, "ребёнок готов", in, child(ep), withStatus("ready"))
	mk(t, s, "сирота: ждёт владельца", in, withStatus("waiting_owner"))
	mk(t, s, "сирота: ждёт устройство", in, withStatus("waiting_device"))
	mk(t, s, "сирота: тест", in, withStatus("testing"))
	blocker := mk(t, s, "блокер", in, withStatus("in_progress"))
	mk(t, s, "заблокирована", in, withStatus("in_progress"), func(n *NewTask) { n.BlockedBy = []int64{blocker} })
	closed := mk(t, s, "закрыта, блокер открыт", in, func(n *NewTask) { n.BlockedBy = []int64{blocker} })
	done := "done"
	if _, err := s.Update(ctx, closed, Patch{Status: &done, Author: "test"}); err != nil {
		t.Fatal(err)
	}

	for _, scope := range [][2]string{{"", ""}, {"w", ""}} {
		rep, err := s.Status(ctx, scope[0], scope[1])
		if err != nil {
			t.Fatal(err)
		}
		var withBlocked int
		for _, c := range rep.Counters {
			if c.Marker {
				withBlocked = c.N
			}
			if got := statusTotal(t, s, c.Href); got != c.N {
				t.Errorf("счётчик %s: %d, поиск %d (%s)", c.Label, c.N, got, c.Href)
			}
		}
		if withBlocked != 1 {
			t.Errorf("Blocked: %d, ждали 1 (закрытая не считается)", withBlocked)
		}
		for _, l := range rep.Lists {
			if l.Total == 0 {
				continue
			}
			if got := statusTotal(t, s, l.Href); got != l.Total {
				t.Errorf("список %s: %d, поиск %d (%s)", l.Key, l.Total, got, l.Href)
			}
		}
		for _, g := range append(append([]StatusGroup{}, rep.Epics...), rep.Projects...) {
			if g.Href == "" {
				continue
			}
			if got := statusTotal(t, s, g.Href); got != g.Total {
				t.Errorf("группа %s: %d, поиск %d (%s)", g.Name, g.Total, got, g.Href)
			}
		}
		for _, r := range rep.Matrix.Rows {
			n := 0
			for _, c := range r.Cells {
				n += c.N
				if c.N > 0 {
					if got := statusTotal(t, s, c.Href); got != c.N {
						t.Errorf("ячейка %s: %d, поиск %d (%s)", r.Name, c.N, got, c.Href)
					}
				}
			}
			if n != r.Total {
				t.Errorf("строка %s: %d != %d", r.Name, n, r.Total)
			}
		}
		// «In progress» — все активные не-очередь не-ревью: In Progress и Testing.
		for _, l := range rep.Lists {
			if l.Key == "progress" && !strings.Contains(l.Href, "testing") {
				t.Errorf("ссылка «In progress» без Testing: %s", l.Href)
			}
		}
	}
}
