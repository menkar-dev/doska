package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Сервис спринтов на фейках портов: ни базы, ни store.

type fakeSprintReads struct {
	issue.SprintRepo
	list   []*issue.Sprint
	points int // сколько раз прочитали точки burndown
	reads  int // сколько раз прочитали спринт
}

func (r *fakeSprintReads) SprintProjects(context.Context, int64) ([]string, error) { return []string{"a"}, nil }

func (r *fakeSprintReads) Sprint(_ context.Context, id int64) (*issue.Sprint, bool, error) {
	r.reads++
	for _, sp := range r.list {
		if sp.ID == id {
			c := *sp
			return &c, true, nil
		}
	}
	return nil, false, nil
}

func (r *fakeSprintReads) Sprints(_ context.Context, closed bool) ([]*issue.Sprint, error) {
	out := []*issue.Sprint{}
	for _, sp := range r.list {
		if closed || sp.State != "closed" {
			c := *sp
			out = append(out, &c)
		}
	}
	return out, nil
}

func (r *fakeSprintReads) BurndownPoints(context.Context, int64) ([]issue.BurnPoint, error) {
	r.points++
	return []issue.BurnPoint{{Day: "2026-12-01", Scope: 8, Remaining: 8}}, nil
}

type fakeSprintUnits struct{ writes int }

func (u *fakeSprintUnits) Write(context.Context, func(issue.SprintUnit) error) error {
	u.writes++
	return errWrote
}

func newSprintSvc(admin bool) (*SprintService, *fakeSprintReads, *fakeSprintUnits) {
	capa := 8
	r := &fakeSprintReads{list: []*issue.Sprint{
		{ID: 1, Name: "S1", State: "active", StartDate: "2026-12-01", EndDate: "2026-12-14", Capacity: &capa, Points: 10, DonePoints: 5},
		{ID: 2, Name: "S2", State: "planned"},
		{ID: 3, Name: "S0", State: "closed"},
	}}
	u := &fakeSprintUnits{}
	return NewSprintService(r, u, nil, nil, fakeAccess{admin: admin}, func() string { return "2026-12-10" }), r, u
}

func TestSprintWritesRefuseNonAdminBeforeAnyRead(t *testing.T) {
	svc, r, u := newSprintSvc(false)
	ctx := context.Background()
	check := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := svc.Create(ctx, SprintInputDTO{})
	check("create", err)
	_, err = svc.Update(ctx, 1, SprintInputDTO{})
	check("update", err)
	_, err = svc.Start(ctx, 2, SprintInputDTO{})
	check("start", err)
	_, err = svc.Complete(ctx, 1, CompleteInputDTO{})
	check("complete", err)
	check("delete", svc.Delete(ctx, 2, 0, ""))
	if u.writes != 0 || r.points != 0 || r.reads != 0 {
		t.Errorf("при отказе трогали единицу работы %d раз, точки %d, спринт %d", u.writes, r.points, r.reads)
	}
}

func TestSprintWriteByAdminReachesUnit(t *testing.T) {
	svc, _, u := newSprintSvc(true)
	if _, err := svc.Create(context.Background(), SprintInputDTO{}); !errors.Is(err, errWrote) || u.writes != 1 {
		t.Fatalf("администратор должен дойти до записи: %v, записей %d", err, u.writes)
	}
}

func TestSprintReadsMarkDaysLeftAndKeepJSONShape(t *testing.T) {
	svc, _, _ := newSprintSvc(false)
	ctx := context.Background()
	sp, err := svc.Get(ctx, 1)
	if err != nil || sp.DaysLeft == nil || *sp.DaysLeft != 4 || !sp.Over || sp.Percent != 50 {
		t.Fatalf("спринт: %+v, %v", sp, err)
	}
	b, _ := json.Marshal(sp)
	got := string(b)
	if !strings.Contains(got, `"days_left":4`) || !strings.Contains(got, `"capacity":8`) || strings.Contains(got, "percent") || strings.Contains(got, "over") {
		t.Errorf("JSON: %s", got)
	}
	if _, err := svc.Get(ctx, 99); i18n.ErrKey(err) != "err.nf.sprint_id" {
		t.Errorf("нет такого: %v", err)
	}
	open, err := svc.List(ctx, false)
	if err != nil || len(open) != 2 || open[0].ID != 1 {
		t.Fatalf("открытые: %v %v", open, err)
	}
	if q, _ := svc.Quick(ctx); q == nil || q.ID != 1 {
		t.Errorf("быстрый выбор: %+v", q)
	}
}

func (r *fakeSprintReads) BurndownTasks(context.Context, int64) ([]issue.BurnTask, error) {
	return []issue.BurnTask{{Points: 3}, {Points: 2, Done: true, DoneAt: "2026-12-03T12:00:00.000Z"}}, nil
}

// Точки сняты по всей доске: кому видно не всё, тому дни считаются по видимым задачам.
func TestSprintBurndownByVisibility(t *testing.T) {
	svc, r, _ := newSprintSvc(false)
	days, err := svc.Burndown(context.Background(), 1)
	if err != nil || len(days) != 14 || r.points != 0 {
		t.Fatalf("видит не всё — дни без чтения точек: %v %v %d", days, err, r.points)
	}
	if first, last := days[0], days[9]; *first.Scope != 5 || *first.Remaining != 5 || first.Ideal != 5 || *last.Remaining != 3 || days[10].Scope != nil {
		t.Errorf("дни по видимым: %+v", days)
	}
	svc, r, _ = newSprintSvc(true)
	days, err = svc.Burndown(context.Background(), 1)
	if err != nil || len(days) != 14 || r.points != 1 {
		t.Fatalf("администратору — дни: %d %v", len(days), err)
	}
	if _, err := svc.Burndown(context.Background(), 99); i18n.ErrKey(err) != "err.nf.sprint_id" {
		t.Errorf("нет спринта: %v", err)
	}
}
