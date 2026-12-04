package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// BOARD-34: «Готова к работе» стоит в категории active (колонка доски), но
// «в работе» не считается — флаг очереди у статуса.

// withReady — процессу проекта добавляется статус ready (active) с флагом
// очереди сразу за бэклогом; переходы в тестовом процессе свободные.
func withReady(t *testing.T, s *Store, project string, queue bool) *Workflow {
	t.Helper()
	ctx := context.Background()
	wf, err := s.WorkflowOf(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	in := WorkflowInput{Name: wf.Name, Transitions: wf.Transitions, Author: "test"}
	for _, st := range wf.Statuses {
		if st.Key == "ready" {
			continue
		}
		in.Statuses = append(in.Statuses, st)
		if st.Key == "todo" {
			in.Statuses = append(in.Statuses, WStatus{Key: "ready", Label: "Готова к работе", Color: "#74c0fc", Category: "active", Queue: queue})
		}
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil {
		t.Fatal(err)
	}
	wf, _ = s.WorkflowOf(ctx, project)
	return wf
}

func TestQueueFlagOnlyForActive(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	wf, _ := s.WorkflowOf(ctx, "infra")
	in := WorkflowInput{Name: wf.Name, Statuses: append([]WStatus{}, wf.Statuses...), Transitions: wf.Transitions, Author: "test"}
	for i := range in.Statuses {
		if in.Statuses[i].Key == "waiting_owner" {
			in.Statuses[i].Queue = true
		}
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "only for statuses of category active") {
		t.Fatalf("очередь у waiting: %v", err)
	}
	wf = withReady(t, s, "infra", true)
	if st := wf.Status("ready"); st == nil || !st.Queue || st.Category != "active" {
		t.Fatalf("ready: %+v", st)
	}
	// Копия процесса несёт флаг.
	cp, err := s.CreateWorkflow(ctx, WorkflowInput{Name: "Копия", CopyFrom: wf.ID, Author: "test"})
	if err != nil || cp.Status("ready") == nil || !cp.Status("ready").Queue {
		t.Fatalf("копия: %v %+v", err, cp)
	}
}

func TestQueueCountsApartFromWork(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return day }
	withReady(t, s, "infra", true)
	who := func(a string) func(*NewTask) { return func(n *NewTask) { n.Assignee = a } }
	v, err := s.CreateVersion(ctx, "infra", VersionInput{Name: ptr("1.0"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	rel := func(n *NewTask) { n.FixVersion = "1.0" }
	in := func(n *NewTask) { n.Project = "infra" }
	r1 := mk(t, s, "готова 1", in, who(owner), withStatus("ready"), rel)
	mk(t, s, "готова 2", in, withStatus("ready"), rel)
	w := mk(t, s, "в работе", in, who(owner), withStatus("in_progress"), rel)
	mk(t, s, "ждёт", in, who(owner), withStatus("waiting_owner"))
	mk(t, s, "бэклог", in, who(owner))

	if tk, _ := s.Get(ctx, r1); !tk.Queue || tk.Category != "active" {
		t.Fatalf("задача в ready: queue=%v category=%s", tk.Queue, tk.Category)
	}
	d, err := s.Dashboard(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	counts := func(cs []DashCount) map[string]int {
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
	f, err := s.Flow(ctx, "infra", 1, "")
	if err != nil || len(f.Days) != 1 {
		t.Fatalf("flow: %v %+v", err, f)
	}
	if got := f.Days[0].Values; got["active"] != 1 || got["queue"] != 2 || got["waiting"] != 1 || got["backlog"] != 1 {
		t.Fatalf("срез: %+v", got)
	}
	svg := string(flowSVG(f))
	if !strings.Contains(svg, `class="c-queue"`) || !strings.Contains(svg, `class="c-active"`) {
		t.Fatalf("CFD: %s", svg)
	}
	// Прогресс релиза — тоже.
	rps, err := s.ReleaseReport(ctx, "infra")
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
	withReady(t, s, "infra", false)
	if got := flowAt(t, s, "infra", 1)[0].Values; got["active"] != 3 || got["queue"] != 0 {
		t.Fatalf("без флага: %+v", got)
	}
	if d, _ := s.Dashboard(ctx, ""); counts(d.BoardCounts)["active"] != 3 {
		t.Fatalf("без флага, доска: %+v", d.BoardCounts)
	}
}

func TestDashboardPageShowsQueueCounters(t *testing.T) {
	s := newTestStore(t)
	withReady(t, s, "infra", true)
	mk(t, s, "готова", withStatus("ready"))
	mk(t, s, "в работе", withStatus("in_progress"))
	h, err := newHandler(s, nil, Config{AllowedHosts: []string{"*"}})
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

func TestMigration23FlagsReadyAsQueue(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v22.db")
	db := migrateTo(t, path, 22)
	today := time.Now().Format(dateLayout)
	// Как на живой доске: ready перенесён в active, в нём задачи.
	mustExec(t, db, `UPDATE workflow_statuses SET pos = pos + 1 WHERE workflow_id = 1 AND pos >= 1`)
	mustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos) VALUES (1, 'ready', 'Готова к работе', '', 'active', 1)`)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 4)`)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq) VALUES
		(1, 'готова', 'ready', 'p', 'ia', 'x', 'x', 1),
		(2, 'готова', 'ready', 'p', 'ib', 'x', 'x', 2),
		(3, 'в работе', 'in_progress', 'p', 'ic', 'x', 'x', 3)`)
	mustExec(t, db, `INSERT INTO flow_daily(project, day, category, tasks, points) VALUES ('p', ?, 'active', 3, 0), ('p', '2026-01-01', 'active', 3, 0)`, today)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v22 → v23: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v22-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	wf, _ := s.WorkflowOf(context.Background(), "p")
	for _, st := range wf.Statuses {
		if st.Queue != (st.Key == "ready") {
			t.Fatalf("флаг очереди: %+v", st)
		}
	}
	if st := wf.Status("ready"); st.Category != "active" {
		t.Fatalf("категорию не трогаем: %+v", st)
	}
	var act, q, old int
	s.db.QueryRow(`SELECT tasks FROM flow_daily WHERE project = 'p' AND day = ? AND category = 'active'`, today).Scan(&act)
	s.db.QueryRow(`SELECT tasks FROM flow_daily WHERE project = 'p' AND day = ? AND category = 'queue'`, today).Scan(&q)
	s.db.QueryRow(`SELECT tasks FROM flow_daily WHERE project = 'p' AND day = '2026-01-01' AND category = 'active'`).Scan(&old)
	if act != 1 || q != 2 || old != 3 {
		t.Fatalf("срез сегодня: active %d, queue %d; прошлый день %d", act, q, old)
	}
}
