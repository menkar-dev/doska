package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func demoBoard(t *testing.T) (*store.Store, *Service) {
	t.Helper()
	// Без проектов и задач тестового набора: такой выходит новая доска.
	s, err := store.OpenMem(t, 7*24*time.Hour)
	store.Must(t, err)
	files, err := store.NewFiles(t.TempDir(), 1<<20, time.Hour)
	store.Must(t, err)
	s.Files = files
	return s, New(s)
}

func pending(t *testing.T, s *store.Store) {
	t.Helper()
	// Тестовая база открыта «с нуля», но хелпер мог уже что-то в неё положить: пометка ставится явно.
	_, err := s.DB.Exec(`INSERT INTO demo_state(id, state, at) VALUES (1, 'pending', '2026-01-01') ON CONFLICT DO NOTHING`)
	store.Must(t, err)
}

func count(t *testing.T, s *store.Store, query string) (n int) {
	t.Helper()
	store.Must(t, s.DB.QueryRow(query).Scan(&n))
	return n
}

// Таблицы, которые установка демо заполняет: после удаления в них столько же строк, сколько было.
var demoTables = []string{"tasks", "task_tags", "task_links", "task_keys", "entries", "entry_revisions", "watchers",
	"notifications", "worklogs", "attachments", "projects", "project_members", "project_role_members", "workflows",
	"workflow_statuses", "workflow_transitions", "labels", "versions", "sprints", "sprint_burndown", "sprint_tasks",
	"saved_filters", "users"}

func rows(t *testing.T, s *store.Store) map[string]int {
	out := map[string]int{}
	for _, tb := range demoTables {
		out[tb] = count(t, s, "SELECT COUNT(*) FROM "+tb)
	}
	return out
}

func TestDemoFreshBoard(t *testing.T) {
	for _, now := range []time.Time{time.Time{}, time.Date(2028, 2, 29, 11, 0, 0, 0, time.Local), time.Date(2027, 1, 1, 0, 1, 0, 0, time.Local)} {
		s, svc := demoBoard(t)
		if !now.IsZero() {
			s.Now = func() time.Time { return now }
		}
		ctx := context.Background()
		pending(t, s)
		store.Must(t, svc.Demo().AutoInstall(ctx, true))
		d, err := svc.Demo().State(ctx)
		store.Must(t, err)
		if !d.Installed || d.Project != "brambletail" {
			t.Fatalf("демо не встало: %+v", d)
		}
		tasks := count(t, s, "SELECT COUNT(*) FROM tasks")
		store.Must(t, svc.Demo().AutoInstall(ctx, true))
		if n := count(t, s, "SELECT COUNT(*) FROM tasks"); n != tasks {
			t.Fatalf("повторный старт добавил задачи: %d → %d", tasks, n)
		}
		demoReports(t, s, svc, d.Project)

		store.Must(t, svc.Demo().Remove(ctx))
		store.Must(t, svc.Demo().AutoInstall(ctx, true))
		for tb, n := range rows(t, s) {
			// Стандартный процесс, владелец и агенты из миграций были и до демо.
			switch tb {
			case "workflows", "workflow_statuses", "workflow_transitions", "users":
				continue
			}
			if n != 0 {
				t.Errorf("после удаления в %s строк: %d", tb, n)
			}
		}
		if n := count(t, s, "SELECT COUNT(*) FROM flow_daily"); n != 0 {
			t.Errorf("после удаления в flow_daily строк: %d", n)
		}
		if n := count(t, s, "SELECT COUNT(*) FROM users WHERE username IN ('maya', 'atlas-dev', 'echo-qa')"); n != 0 {
			t.Errorf("учётки демо остались: %d", n)
		}
	}
}

func demoReports(t *testing.T, s *store.Store, svc *Service, project string) {
	t.Helper()
	ctx := context.Background()
	r := svc.Reports()
	vel, err := r.Velocity(ctx, 8)
	store.Must(t, err)
	if len(vel.Sprints) != 6 || vel.Average <= 0 {
		t.Fatalf("velocity: %+v", vel)
	}
	sps, err := svc.Sprints().List(ctx, true)
	store.Must(t, err)
	for _, sp := range sps {
		bd, err := svc.Sprints().Burndown(ctx, sp.ID)
		store.Must(t, err)
		if len(bd) == 0 {
			t.Fatalf("burndown %s пуст", sp.Name)
		}
	}
	flow, err := r.Flow(ctx, project, 90, "tasks")
	store.Must(t, err)
	if len(flow.Days) < 85 {
		t.Fatalf("flow: дней %d", len(flow.Days))
	}
	seen := map[string]bool{}
	for _, d := range flow.Days {
		for c, n := range d.Values {
			seen[c] = seen[c] || n > 0
		}
	}
	for _, c := range []string{"done", "active", "queue", "backlog", "waiting", "cancelled"} {
		if !seen[c] {
			t.Errorf("flow: категории %s не было ни дня", c)
		}
	}
	rel, err := r.Releases(ctx, project)
	store.Must(t, err)
	if len(rel) != 2 || len(rel[0].Cats) == 0 || len(rel[1].Cats) == 0 {
		b, _ := json.Marshal(rel)
		t.Fatalf("releases: %s", b)
	}
	rm, err := r.Roadmap(ctx, project, true)
	store.Must(t, err)
	if len(rm.Items) != 8 {
		t.Fatalf("roadmap: %d", len(rm.Items))
	}
	dash, err := r.Dashboard(ctx, "")
	store.Must(t, err)
	if dash.MineTotal == 0 || dash.WaitingTotal == 0 || dash.BlockersTotal == 0 || len(dash.Sprints) != 1 || len(dash.Releases) != 1 {
		t.Fatalf("dashboard: mine %d waiting %d blockers %d sprints %d releases %d", dash.MineTotal, dash.WaitingTotal,
			dash.BlockersTotal, len(dash.Sprints), len(dash.Releases))
	}
	st, err := r.Status(ctx, "", "")
	store.Must(t, err)
	if st.Total == 0 || len(st.Epics) == 0 {
		t.Fatalf("status: %d задач, эпиков %d", st.Total, len(st.Epics))
	}
	act, err := svc.Comments().Activity(ctx, ActivityQueryDTO{Limit: 50})
	store.Must(t, err)
	if len(act.Items) == 0 {
		t.Fatal("лента пуста")
	}
	in, err := svc.Notifications().List(ctx, NotifyFilterDTO{Who: store.Owner(), Limit: 50})
	store.Must(t, err)
	if len(in.Items) == 0 || in.Unread == 0 {
		t.Fatal("входящие владельца пусты")
	}
	filters, err := svc.Filters().List(ctx)
	store.Must(t, err)
	if len(filters) != 3 {
		t.Fatalf("фильтров %d", len(filters))
	}
	for _, f := range filters {
		res, err := s.Search(ctx, store.SearchInput{JQL: f.JQL})
		store.Must(t, err)
		if len(res.Tasks) == 0 {
			t.Errorf("фильтр %q ничего не находит", f.Name)
		}
	}
	// Журнал читается: статусы и спринты названы словами.
	id, err := svc.Resolve(ctx, "DEMO-12")
	store.Must(t, err)
	det, err := svc.Tasks().Detail(ctx, id)
	store.Must(t, err)
	if len(det.Log) < 3 {
		t.Fatalf("журнал DEMO-12: %d записей", len(det.Log))
	}
	if testing.Verbose() {
		for _, e := range det.Log {
			t.Log(e.Author, e.Text)
		}
		for _, v := range vel.Sprints {
			t.Log(v.Name, v.Committed, v.Done, v.Scope, v.CarriedOver)
		}
	}
}

func TestDemoStaysAway(t *testing.T) {
	ctx := context.Background()
	t.Run("пустая пометка: доска уже жила", func(t *testing.T) {
		s, svc := demoBoard(t)
		_, err := s.DB.Exec(`DELETE FROM demo_state`)
		store.Must(t, err)
		store.Must(t, svc.Demo().AutoInstall(ctx, true))
		if n := count(t, s, "SELECT COUNT(*) FROM projects"); n != 0 {
			t.Fatalf("проектов %d", n)
		}
	})
	t.Run("есть проект", func(t *testing.T) {
		s, svc := demoBoard(t)
		pending(t, s)
		store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "web", Author: "test"})))
		before := rows(t, s)
		store.Must(t, svc.Demo().AutoInstall(ctx, true))
		for tb, n := range rows(t, s) {
			if n != before[tb] {
				t.Errorf("%s: %d → %d", tb, before[tb], n)
			}
		}
		if n := count(t, s, "SELECT COUNT(*) FROM demo_state"); n != 0 {
			t.Fatal("ожидание не снято")
		}
	})
	t.Run("выключено", func(t *testing.T) {
		s, svc := demoBoard(t)
		pending(t, s)
		store.Must(t, svc.Demo().AutoInstall(ctx, false))
		store.Must(t, svc.Demo().AutoInstall(ctx, true))
		if n := count(t, s, "SELECT COUNT(*) FROM projects"); n != 0 {
			t.Fatalf("проектов %d", n)
		}
	})
}

// Демо кнопкой на живой доске: префикс DEMO занят, идёт свой спринт, общие отчёты демо не видят, удаление не
// трогает чужого.
func TestDemoNextToRealProject(t *testing.T) {
	ctx := context.Background()
	s, svc := demoBoard(t)
	prefix := "DEMO"
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "web", Prefix: &prefix, Author: "test"})))
	store.Mk(t, s, "своя", func(n *store.NewTask) { n.Project, n.Assignee = "web", store.Owner() }, store.WithStatus("in_progress"))
	sp := store.MkSprint(t, s, "web", "Vet Sprint 1", 0)
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})))
	before := rows(t, s)

	general := func() string {
		r := svc.Reports()
		dash, err := r.Dashboard(ctx, "")
		store.Must(t, err)
		st, err := r.Status(ctx, "", "")
		store.Must(t, err)
		vel, err := r.Velocity(ctx, 8)
		store.Must(t, err)
		flow, err := r.Flow(ctx, "", 30, "tasks")
		store.Must(t, err)
		own, err := r.Flow(ctx, "web", 30, "tasks")
		store.Must(t, err)
		act, err := svc.Comments().Activity(ctx, ActivityQueryDTO{Limit: 100})
		store.Must(t, err)
		in, err := svc.Notifications().List(ctx, NotifyFilterDTO{Who: store.Owner(), Limit: 100})
		store.Must(t, err)
		b, err := json.Marshal([]any{dash.MineTotal, dash.WaitingTotal, dash.BlockersTotal, dash.BoardCounts, len(dash.Releases),
			st.Total, st.Counters, vel, flow.Days, own.Days, len(act.Items), len(in.Items), in.Unread})
		store.Must(t, err)
		return string(b)
	}
	was := general()
	d, err := svc.Demo().Install(ctx)
	store.Must(t, err)
	if d.Project != "brambletail" || count(t, s, "SELECT COUNT(*) FROM projects WHERE prefix = 'DEMO2'") != 1 {
		t.Fatalf("префикс: %+v", d)
	}
	if count(t, s, "SELECT COUNT(*) FROM sprints WHERE state = 'active'") != 1 {
		t.Fatal("второй идущий спринт")
	}
	if _, err := svc.Demo().Install(ctx); err == nil {
		t.Fatal("вторая установка прошла")
	}
	if now := general(); now != was {
		t.Fatalf("общие отчёты изменились:\n%s\n%s", was, now)
	}
	vel, err := svc.Reports().Velocity(ctx, 8, d.Project)
	store.Must(t, err)
	if len(vel.Sprints) != 6 {
		t.Fatalf("velocity демо: %d", len(vel.Sprints))
	}
	agent := issue.WithPrincipal(ctx, &issue.Principal{Name: "bob"})
	if _, err := svc.Demo().Install(agent); err == nil {
		t.Fatal("не администратору можно ставить демо")
	}
	if err := svc.Demo().Remove(agent); err == nil {
		t.Fatal("не администратору можно удалять демо")
	}
	store.Must(t, svc.Demo().Remove(ctx))
	for tb, n := range rows(t, s) {
		if n != before[tb] {
			t.Errorf("%s после удаления: %d, было %d", tb, n, before[tb])
		}
	}
	if now := general(); now != was {
		t.Fatalf("после удаления отчёты другие:\n%s\n%s", was, now)
	}
}
