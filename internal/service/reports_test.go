package service

import (
	"context"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Правила отчётов на фейках портов: ни базы, ни store.

type fakeReportRepo struct {
	issue.ReportRepo
	kinds   map[string]int
	blocked int
	waits   map[int64]bool
	seed    string
	days    map[string]bool
	sums    map[string]map[string]int
	cats    map[int64][]issue.CatTotals
	epics   []issue.EpicTotals
}

func (r *fakeReportRepo) OpenCounts(context.Context) (map[string]int, int, error) {
	return r.kinds, r.blocked, nil
}
func (r *fakeReportRepo) WaitsOwnerTasks(context.Context) (map[int64]bool, error) {
	return r.waits, nil
}
func (r *fakeReportRepo) FlowSeedDay(context.Context, string) (string, bool, error) {
	return r.seed, r.seed != "", nil
}
func (r *fakeReportRepo) FlowDays(context.Context, string) (map[string]bool, error) {
	return r.days, nil
}
func (r *fakeReportRepo) FlowSums(context.Context, string, string, bool) (map[string]map[string]int, error) {
	return r.sums, nil
}
func (r *fakeReportRepo) VersionCategories(_ context.Context, v int64) ([]issue.CatTotals, error) {
	return r.cats[v], nil
}
func (r *fakeReportRepo) EpicTotals(context.Context, []int64) ([]issue.EpicTotals, error) {
	return r.epics, nil
}

type fakeReportTasks struct{ all []*issue.Task }

func (f fakeReportTasks) List(_ context.Context, fl store.Filter) ([]*issue.Task, error) {
	var out []*issue.Task
	for _, t := range f.all {
		if len(fl.Type) > 0 && t.Type != fl.Type[0] {
			continue
		}
		if len(fl.Category) > 0 && !contains(fl.Category, t.Category) {
			continue
		}
		if fl.HasOpenBlockers && len(t.OpenBlockers) == 0 {
			continue
		}
		if fl.Assignee == "mine" && t.Assignee != store.Owner() {
			continue
		}
		if len(fl.IDs) > 0 && !containsID(fl.IDs, t.ID) {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func contains(ss []string, v string) bool {
	for _, s := range ss {
		if s == v {
			return true
		}
	}
	return false
}

type fakeReportProjects struct{}

func (fakeReportProjects) Get(_ context.Context, key string) (*ProjectDTO, error) {
	return &ProjectDTO{Key: key, Name: key}, nil
}
func (fakeReportProjects) List(context.Context, bool) ([]*ProjectDTO, error) {
	return []*ProjectDTO{{Key: "infra", Name: "Infra"}}, nil
}

type fakeReportVersions struct{ list []*VersionDTO }

func (f fakeReportVersions) List(context.Context, string, bool) ([]*VersionDTO, error) {
	return f.list, nil
}

type fakeReportSprints struct{}

func (fakeReportSprints) Active(context.Context) (*SprintDTO, error) { return nil, nil }
func (fakeReportSprints) Closed(context.Context) ([]*SprintDTO, error) {
	return nil, nil
}
func (fakeReportSprints) ID(context.Context, string) (int64, error)      { return 0, nil }
func (fakeReportSprints) Get(context.Context, int64) (*SprintDTO, error) { return nil, nil }
func (fakeReportSprints) Burndown(context.Context, int64) ([]BurnDayDTO, error) {
	return nil, nil
}
func (fakeReportSprints) CarriedOver(context.Context, *SprintDTO) (*CarriedOverDTO, error) {
	return nil, nil
}
func (fakeReportSprints) carriedTotals(context.Context) (map[int64]CarriedOverDTO, error) {
	return nil, nil
}

func reportsOn(repo *fakeReportRepo, ts []*issue.Task, vs []*VersionDTO, day time.Time) *ReportService {
	return NewReportService(repo, nil, fakeReportTasks{ts}, fakeReportSprints{}, fakeReportProjects{}, fakeReportVersions{vs},
		func() time.Time { return day })
}

func TestFlowCarriesLastSliceForwardAndKeepsApprox(t *testing.T) {
	day := time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local)
	repo := &fakeReportRepo{
		seed: "2026-11-01",
		days: map[string]bool{"2026-11-01": true, "2026-11-04": false},
		sums: map[string]map[string]int{
			"2026-11-01": {"backlog": 2},
			"2026-11-04": {"done": 1, "backlog": 1},
		},
	}
	f, err := reportsOn(repo, nil, nil, day).Flow(context.Background(), "infra", 4, "")
	if err != nil || len(f.Days) != 4 {
		t.Fatalf("flow: %v %+v", err, f)
	}
	if d := f.Days[0]; d.Day != "2026-11-02" || !d.Approx || d.Values["backlog"] != 2 {
		t.Fatalf("день до среза наследует посев: %+v", d)
	}
	if d := f.Days[2]; d.Day != "2026-11-04" || d.Approx || d.Values["done"] != 1 || d.Values["backlog"] != 1 {
		t.Fatalf("день со срезом: %+v", d)
	}
	if d := f.Days[3]; d.Values["done"] != 1 || d.Approx {
		t.Fatalf("день без среза наследует предыдущий: %+v", d)
	}
	if _, err := reportsOn(repo, nil, nil, day).Flow(context.Background(), "", 400, ""); err == nil {
		t.Fatal("больше 365 дней — отказ")
	}
}

func TestReleasesSharesAndOverdue(t *testing.T) {
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	repo := &fakeReportRepo{cats: map[int64][]issue.CatTotals{
		1: {{Category: "backlog", Tasks: 1, Points: 5}, {Category: "done", Tasks: 1, Points: 3}},
		2: {{Category: "queue", Tasks: 2}},
	}}
	vs := []*VersionDTO{
		{ID: 1, Status: "unreleased", ReleaseDate: "2026-12-01"},
		{ID: 2, Status: "released", ReleaseDate: "2026-11-01"},
	}
	rs, err := reportsOn(repo, nil, vs, day).Releases(context.Background(), "infra")
	if err != nil || len(rs) != 2 {
		t.Fatalf("releases: %v %+v", err, rs)
	}
	if !rs[0].Overdue || rs[1].Overdue {
		t.Fatalf("просрочка только у невыпущенной: %+v", rs)
	}
	if c := rs[0].Cats; len(c) != 2 || c[0].Category != "done" || c[0].Pct != 37 || c[1].Category != "backlog" || c[1].Pct != 62 {
		t.Fatalf("доли по SP: %+v", c)
	}
	if c := rs[1].Cats; len(c) != 1 || c[0].Pct != 100 {
		t.Fatalf("без оценок — по задачам: %+v", c)
	}
}

func TestRoadmapDerivesDatesFromChildrenAndVersion(t *testing.T) {
	day := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	ver := int64(7)
	min, max := "2026-05-05", "2026-06-20"
	epics := []*issue.Task{
		{ID: 1, Type: "epic", Category: "active", Start: "2026-05-01", Due: "2026-05-15", CreatedAt: "2026-04-01T10:00:00Z"},
		{ID: 2, Type: "epic", Category: "active", CreatedAt: "2026-04-01T10:00:00Z"},
		{ID: 3, Type: "epic", Category: "backlog", FixVersionID: &ver, CreatedAt: "2026-05-02T10:00:00Z"},
		{ID: 4, Type: "epic", Category: "cancelled", CreatedAt: "2026-05-02T10:00:00Z"},
	}
	repo := &fakeReportRepo{epics: []issue.EpicTotals{{Epic: 2, MinStart: &min, MaxDue: &max, Children: 2, Done: 1}}}
	rm, err := reportsOn(repo, epics, []*VersionDTO{{ID: 7, ReleaseDate: "2026-07-01"}}, day).Roadmap(context.Background(), "infra", false)
	if err != nil || len(rm.Items) != 3 {
		t.Fatalf("roadmap: %v %+v", err, rm)
	}
	own, kids, byVer := rm.Items[0], rm.Items[1], rm.Items[2]
	if own.StartFrom != "start_date" || own.EndFrom != "due" || !own.Overdue {
		t.Fatalf("свои даты: %+v", own)
	}
	if kids.Start != "2026-05-05" || kids.End != "2026-06-20" || kids.StartFrom != "subtasks" || kids.EndFrom != "subtasks" || kids.Pct != 50 {
		t.Fatalf("по подзадачам: %+v", kids)
	}
	if byVer.End != "2026-07-01" || byVer.EndFrom != "version" || byVer.StartFrom != "created" {
		t.Fatalf("по версии: %+v", byVer)
	}
	if rm.From > "2026-04-24" || rm.To < "2026-07-01" || rm.TodayX <= 0 || rm.TodayX >= 100 {
		t.Fatalf("шкала: %s—%s %v", rm.From, rm.To, rm.TodayX)
	}
}

func TestDashboardWaitingOnMeAndCounts(t *testing.T) {
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	mineTask := &issue.Task{ID: 1, Key: "INF-1", Category: "active", Assignee: store.Owner()}
	waits := &issue.Task{ID: 2, Key: "INF-2", Category: "waiting", Assignee: "claude-a", StatusLabel: "Waiting owner"}
	held := &issue.Task{ID: 3, Key: "INF-3", Category: "backlog", Assignee: "claude-a", OpenBlockers: []int64{1}}
	repo := &fakeReportRepo{kinds: map[string]int{"active": 4}, blocked: 2, waits: map[int64]bool{2: true}}
	d, err := reportsOn(repo, []*issue.Task{mineTask, waits, held}, nil, day).Dashboard(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.WaitingOnMe) != 2 || d.WaitingOnMe[0].Task.ID != 2 || d.WaitingOnMe[0].Reason != "Waiting owner" ||
		d.WaitingOnMe[1].Reason != "waits for INF-1" {
		t.Fatalf("ждут меня: %+v", d.WaitingOnMe)
	}
	if len(d.Blockers) != 1 || d.Blockers[0].Task.ID != 1 || len(d.Blockers[0].Blocked) != 1 || d.Blockers[0].Blocked[0] != 3 {
		t.Fatalf("блокеры: %+v", d.Blockers)
	}
	var board DashCountDTO
	for _, c := range d.BoardCounts {
		if c.Key == "blocked" {
			board = c
		}
	}
	if board.N != 2 || d.BoardCounts[0].N != 4 {
		t.Fatalf("счётчики доски: %+v", d.BoardCounts)
	}
	if _, err := reportsOn(repo, nil, nil, day).Dashboard(context.Background(), "agents"); err == nil {
		t.Fatal("agents — отказ")
	}
}
