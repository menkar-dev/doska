package issue

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения спринтов без базы: репозиторий в памяти.

type fakeSprintRepoRead struct {
	SprintRepo
	byID     map[int64]*Sprint
	active   *Sprint
	planned  *Sprint
	byName   map[string]int64
	readErr  error
	asked    []string
	closedBy map[int64][]HistMember
}

func (f *fakeSprintRepoRead) Sprint(_ context.Context, id int64) (*Sprint, bool, error) {
	f.asked = append(f.asked, "sprint")
	sp, ok := f.byID[id]
	return sp, ok, f.readErr
}
func (f *fakeSprintRepoRead) ActiveSprint(context.Context) (*Sprint, bool, error) {
	return f.active, f.active != nil, f.readErr
}
func (f *fakeSprintRepoRead) NextPlanned(context.Context, int64) (*Sprint, bool, error) {
	return f.planned, f.planned != nil, f.readErr
}
func (f *fakeSprintRepoRead) SprintByName(_ context.Context, name string) (int64, bool, error) {
	id, ok := f.byName[name]
	return id, ok, f.readErr
}

func TestLoadSprintNotFound(t *testing.T) {
	r := &fakeSprintRepoRead{byID: map[int64]*Sprint{1: {ID: 1, Name: "S1"}}}
	if sp, err := LoadSprint(context.Background(), r, 1); err != nil || sp.Name != "S1" {
		t.Fatalf("есть: %v %v", sp, err)
	}
	if _, err := LoadSprint(context.Background(), r, 9); !errors.Is(err, i18n.ErrNotFound) || errKey(err) != "err.nf.sprint_id" {
		t.Errorf("нет: %v", err)
	}
	r.readErr = errors.New("база")
	if _, err := LoadSprint(context.Background(), r, 1); err == nil || errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("ошибка чтения не должна выглядеть как «нет»: %v", err)
	}
}

func TestSprintRef(t *testing.T) {
	ctx := context.Background()
	r := &fakeSprintRepoRead{
		byID:    map[int64]*Sprint{3: {ID: 3}},
		active:  &Sprint{ID: 7},
		planned: &Sprint{ID: 8},
		byName:  map[string]int64{"Спринт 5": 5},
	}
	for ref, want := range map[string]int64{"3": 3, "#3": 3, " active ": 7, "Current": 7, "NEXT": 8, "Спринт 5": 5} {
		if got, err := SprintRef(ctx, r, ref); err != nil || got != want {
			t.Errorf("%q: %d, %v, ждали %d", ref, got, err, want)
		}
	}
	if _, err := SprintRef(ctx, r, "42"); errKey(err) != "err.nf.sprint_id" {
		t.Errorf("номер без спринта: %v", err)
	}
	if _, err := SprintRef(ctx, r, "нет такого"); errKey(err) != "err.nf.sprint" {
		t.Errorf("имя без спринта: %v", err)
	}
	r.active = nil
	if _, err := SprintRef(ctx, r, "active"); errKey(err) != "err.nf.sprint" {
		t.Errorf("идущего нет: %v", err)
	}
}

func TestQuickSprintAndDaysLeft(t *testing.T) {
	if QuickSprint(nil) != nil {
		t.Error("без открытых спринтов куда класть нечего")
	}
	a, b := &Sprint{ID: 1}, &Sprint{ID: 2}
	if QuickSprint([]*Sprint{a, b}) != a {
		t.Error("первый в порядке доски")
	}
	sp := &Sprint{State: "active", EndDate: "2026-12-14"}
	sp.MarkDaysLeft("2026-12-10")
	if sp.DaysLeft == nil || *sp.DaysLeft != 4 {
		t.Fatalf("дни до конца: %v", sp.DaysLeft)
	}
	late := &Sprint{State: "active", EndDate: "2026-12-14"}
	late.MarkDaysLeft("2026-12-16")
	if *late.DaysLeft != -2 {
		t.Errorf("просрочка: %d", *late.DaysLeft)
	}
	for _, s := range []*Sprint{{State: "planned", EndDate: "2026-12-14"}, {State: "active"}, {State: "closed", EndDate: "2026-12-14"}} {
		if s.MarkDaysLeft("2026-12-10"); s.DaysLeft != nil {
			t.Errorf("дней до конца не должно быть: %+v", s)
		}
	}
}

func TestBurndownDays(t *testing.T) {
	c := 8
	sp := &Sprint{State: "active", StartDate: "2026-12-01", EndDate: "2026-12-05", Committed: &c}
	pts := []BurnPoint{{"2026-12-01", 8, 8}, {"2026-12-02", 8, 5}, {"2026-12-04", 16, 13}}
	days := Burndown(sp, pts, "2026-12-03")
	if len(days) != 5 || days[0].Ideal != 8 || days[4].Ideal != 0 {
		t.Fatalf("дни и идеальная линия: %+v", days)
	}
	// 3-е: точки нет — наследуется вчерашняя; 4-е и позже — будущее.
	if d := days[2]; d.Scope == nil || *d.Scope != 8 || *d.Remaining != 5 {
		t.Errorf("день без записи: %+v", d)
	}
	if days[3].Remaining != nil || days[4].Remaining != nil {
		t.Errorf("будущее нарисовано: %+v %+v", days[3], days[4])
	}
	// Идущий спринт после конца: ось тянется до сегодняшнего дня.
	if got := Burndown(sp, pts, "2026-12-07"); len(got) != 7 {
		t.Errorf("просроченный спринт: %d дней", len(got))
	}
	if HasBurndown(&Sprint{State: "planned", StartDate: "2026-12-01"}, true) || HasBurndown(sp, false) || HasBurndown(&Sprint{State: "active"}, true) {
		t.Error("burndown только у запущенного спринта с датой и только администратору")
	}
}

func TestApplyHist(t *testing.T) {
	five, three := 5, 3
	sp := &Sprint{Tasks: 99, Points: 99}
	ApplyHist(sp, []HistMember{
		{Points: &five, Category: "done"},
		{Points: &three, Category: "active"},
		{Category: "backlog"},
		{Points: &five, Category: "cancelled"},
	})
	if sp.Tasks != 3 || sp.Done != 1 || sp.Points != 8 || sp.DonePoints != 5 || sp.Unestimated != 1 {
		t.Fatalf("сводка: %+v", sp)
	}
	if m := (HistMember{Category: "active"}); !m.Open() || m.Done() || m.Cancelled() {
		t.Errorf("исход: %+v", m)
	}
}
