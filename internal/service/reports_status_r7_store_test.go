package service

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// statusWF — процесс с очередью, ревью, двумя «ждёт» и двумя активными.
func statusWF(t *testing.T, s *store.Store, project string) {
	t.Helper()
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: "Статус " + project, Author: "test", Statuses: []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog"},
		{Key: "ready", Label: "Ready", Category: "active", Queue: true},
		{Key: "in_progress", Label: "In Progress", Category: "active"},
		{Key: "testing", Label: "Verification", Category: "active"}, // не «Testing»: совпадение подписей с qa — баг
		{Key: "review", Label: "Review", Category: "active"},
		{Key: "waiting_owner", Label: "Wait owner", Category: "waiting", WaitsOwner: true},
		{Key: "waiting_device", Label: "Wait device", Category: "waiting"},
		{Key: "done", Label: "Done", Category: "done"},
		{Key: "cancelled", Label: "Cancelled", Category: "cancelled"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, store.ProjectInput{Key: project, WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

func statusTotal(t *testing.T, s *store.Store, href string) int {
	t.Helper()
	u, err := url.Parse(href)
	if err != nil || u.Path != "/search" {
		t.Fatalf("ссылка %q: %v", href, err)
	}
	res, err := s.Search(context.Background(), store.SearchInput{JQL: u.Query().Get("jql")})
	if err != nil {
		t.Fatalf("поиск по %q: %v", href, err)
	}
	return res.Total
}

// r7 B1: давность — по реальному событию смены статуса, а не по created_at.
func TestStatusSinceUsesStatusEvents(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	in := func(n *store.NewTask) { n.Project = "w" }
	older := store.Mk(t, s, "давно", in, store.WithStatus("in_progress"))
	clock = clock.Add(48 * time.Hour)
	newer := store.Mk(t, s, "недавно", in, store.WithStatus("in_progress"))
	moved := clock
	clock = clock.Add(24 * time.Hour)
	rep, err := New(s).Reports().Status(ctx, "w", "")
	if err != nil {
		t.Fatal(err)
	}
	var l StatusListDTO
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
	if l.Rows[1].Since != moved.Format(store.TimeLayout) {
		t.Errorf("Since %q, ждали момент перевода %q", l.Rows[1].Since, moved.Format(store.TimeLayout))
	}
	// Переведённая позже задача берёт время последней смены, а не первой.
	clock = clock.Add(24 * time.Hour)
	back := "testing"
	if _, err := s.Update(ctx, older, store.Patch{Status: &back, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	rep, _ = New(s).Reports().Status(ctx, "w", "")
	for _, x := range rep.Lists {
		if x.Key == "progress" && (x.Rows[len(x.Rows)-1].ID != older || x.Rows[len(x.Rows)-1].AgeHours != 0) {
			t.Errorf("после повторной смены: %+v", x.Rows)
		}
	}
}

// метка не растворяет эпики; эпики по номеру.
func TestStatusLabelKeepsEpics(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	in := func(n *store.NewTask) { n.Project = "w" }
	var epics []int64
	for i := 0; i < 3; i++ {
		epics = append(epics, store.Mk(t, s, "Эпик", in, func(n *store.NewTask) { n.Type = "epic" }))
	}
	lab := func(n *store.NewTask) { n.Tags = []string{"ios"}; n.CreateLabels = true }
	for _, e := range epics[1:] {
		e := e
		store.Mk(t, s, "ребёнок", in, lab, func(n *store.NewTask) { n.Parent = e })
	}
	rep, err := New(s).Reports().Status(ctx, "", "ios")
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
	if !EpicLess("e18", "DOSKA-18", "e100", "DOSKA-100") || EpicLess("e100", "DOSKA-100", "e18", "DOSKA-18") {
		t.Error("DOSKA-18 должен идти раньше DOSKA-100")
	}
}

// задача со статусом вне собранных процессов не пропадает.
func TestStatusKeepsTasksOfUncollectedWorkflows(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	loose := store.Mk(t, s, "без проекта", store.WithStatus("in_progress"))
	inInfra := store.Mk(t, s, "в infra", func(n *store.NewTask) { n.Project = "infra" }, store.WithStatus("waiting_owner"))
	_ = loose
	_ = inInfra
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	sum := func(r *StatusReportDTO) (n int) {
		for _, c := range r.Counters {
			if !c.Marker {
				n += c.N
			}
		}
		return
	}
	rep, err := New(s).Reports().Status(ctx, "", "")
	if err != nil || rep.Total != 1 || sum(rep) != 1 {
		t.Fatalf("без проекта: total %d, сумма %d, %v", rep.Total, sum(rep), err)
	}
	rep, err = New(s).Reports().Status(ctx, "infra", "")
	if err != nil || rep.Total != 1 || sum(rep) != 1 {
		t.Fatalf("архивный проект: total %d, сумма %d, %v", rep.Total, sum(rep), err)
	}
	for _, c := range rep.Counters {
		if c.N > 0 && statusTotal(t, s, c.Href) != c.N {
			t.Errorf("%s: %d, поиск %d", c.Label, c.N, statusTotal(t, s, c.Href))
		}
	}
}

// число рядом со ссылкой равно выдаче поиска по этой ссылке.
func TestStatusNumbersMatchTheirSearch(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	in := func(n *store.NewTask) { n.Project = "w" }
	child := func(p int64) func(*store.NewTask) { return func(n *store.NewTask) { n.Parent = p } }
	ep := store.Mk(t, s, "Эпик", in, func(n *store.NewTask) { n.Type = "epic" })
	story := store.Mk(t, s, "История", in, func(n *store.NewTask) { n.Type = "story" }, child(ep), store.WithStatus("in_progress"))
	store.Mk(t, s, "подзадача истории", in, func(n *store.NewTask) { n.Type = "subtask" }, child(story), store.WithStatus("testing"))
	store.Mk(t, s, "ребёнок ревью", in, child(ep), store.WithStatus("review"))
	store.Mk(t, s, "ребёнок готов", in, child(ep), store.WithStatus("ready"))
	store.Mk(t, s, "сирота: ждёт владельца", in, store.WithStatus("waiting_owner"))
	store.Mk(t, s, "сирота: ждёт устройство", in, store.WithStatus("waiting_device"))
	store.Mk(t, s, "сирота: тест", in, store.WithStatus("testing"))
	blocker := store.Mk(t, s, "блокер", in, store.WithStatus("in_progress"))
	store.Mk(t, s, "заблокирована", in, store.WithStatus("in_progress"), func(n *store.NewTask) { n.BlockedBy = []int64{blocker} })
	closed := store.Mk(t, s, "закрыта, блокер открыт", in, func(n *store.NewTask) { n.BlockedBy = []int64{blocker} })
	done := "done"
	if _, err := s.Update(ctx, closed, store.Patch{Status: &done, Author: "test"}); err != nil {
		t.Fatal(err)
	}

	for _, scope := range [][2]string{{"", ""}, {"w", ""}} {
		rep, err := New(s).Reports().Status(ctx, scope[0], scope[1])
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
		for _, g := range append(append([]StatusGroupDTO{}, rep.Epics...), rep.Projects...) {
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

// задача без проекта, чей статус не входит в собранные процессы: «ждёт владельца» —
// у статуса стандартного процесса, а не другого процесса с тем же ключом.
func TestStatusLooseTaskKeepsWaitsOwner(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	for _, w := range []struct {
		proj string
		sts  []workflow.WStatus
	}{
		{"pb", []workflow.WStatus{{Key: "todo", Label: "Backlog", Category: "backlog"}, {Key: "doing", Label: "Doing", Category: "active"}, {Key: "done", Label: "Done", Category: "done"}}},
		{"pc", []workflow.WStatus{{Key: "todo", Label: "Backlog", Category: "backlog"}, {Key: "waiting_owner", Label: "Parked", Category: "waiting"}, {Key: "done", Label: "Done", Category: "done"}}},
	} {
		wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: "WF " + w.proj, Author: "test", Statuses: w.sts})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateProject(ctx, store.ProjectInput{Key: w.proj, WorkflowID: wf.ID, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	// Остаются собранными только процессы pb: стандартный и pc в выборку не попадают.
	for _, p := range []string{"pc", "tracker", "prilavok", "taskboard", "infra"} {
		_, _ = s.ArchiveProject(ctx, p, true, "test")
	}
	store.Mk(t, s, "без проекта: ждёт владельца", store.WithStatus("waiting_owner"))
	rep, err := New(s).Reports().Status(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rep.Lists {
		if l.Key == "owner" {
			if l.Total != 1 || l.Href == "" {
				t.Fatalf("список owner: %d, href %q; ждали 1 и ссылку", l.Total, l.Href)
			}
			return
		}
	}
	t.Fatal("нет списка owner")
}

// в процессе нет статуса ревью — ссылка списка «ревью» строится и ищет без ошибки.
func TestStatusWithoutReviewStatus(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: "Без ревью", Author: "test", Statuses: []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog"},
		{Key: "doing", Label: "Doing", Category: "active"},
		{Key: "done", Label: "Done", Category: "done"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, store.ProjectInput{Key: "nr", WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	store.Mk(t, s, "в работе", func(n *store.NewTask) { n.Project = "nr" }, store.WithStatus("doing"))
	rep, err := New(s).Reports().Status(ctx, "nr", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rep.Lists {
		if l.Key == "review" {
			if l.Total != 0 {
				t.Errorf("ревью: %d задач без статуса ревью", l.Total)
			}
			if l.Href != "" {
				statusTotal(t, s, l.Href)
			}
		}
	}
}
