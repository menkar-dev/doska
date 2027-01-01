package service

import (
	"context"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

type fakeReportRepo struct {
	issue.ReportRepo
	seed string
	days map[string]bool
	sums map[string]map[string]int
	cats map[int64][]issue.CatTotals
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

func reportsOn(repo *fakeReportRepo, vs []*VersionDTO, day time.Time) *ReportService {
	return NewReportService(repo, nil, nil, fakeReportSprints{}, fakeReportProjects{}, fakeReportVersions{vs},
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
	f, err := reportsOn(repo, nil, day).Flow(context.Background(), "infra", 4, "")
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
	if _, err := reportsOn(repo, nil, day).Flow(context.Background(), "", 400, ""); err == nil {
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
	rs, err := reportsOn(repo, vs, day).Releases(context.Background(), "infra")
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
