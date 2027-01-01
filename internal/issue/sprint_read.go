package issue

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

func LoadSprint(ctx context.Context, r SprintRepo, id int64) (*Sprint, error) {
	sp, found, err := r.Sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.sprint_id", id)
	}
	return sp, nil
}

func SprintRef(ctx context.Context, r SprintRepo, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if n, err := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); err == nil {
		if _, err := LoadSprint(ctx, r, n); err != nil {
			return 0, err
		}
		return n, nil
	}
	var sp *Sprint
	var id int64
	var found bool
	var err error
	switch {
	case strings.EqualFold(ref, "next"):
		sp, found, err = r.NextPlanned(ctx, 0)
	case strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current"):
		sp, found, err = r.ActiveSprint(ctx)
		found = found && !sp.Demo
	default:
		id, found, err = r.SprintByName(ctx, ref)
	}
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, i18n.NotFound("err.nf.sprint", ref)
	}
	if sp != nil {
		id = sp.ID
	}
	return id, nil
}

// open are the open sprints in board order; nil without them.
func QuickSprint(open []*Sprint) *Sprint {
	for _, sp := range open {
		if !sp.Demo {
			return sp
		}
	}
	return nil
}

type BurnPoint struct {
	Day              string
	Scope, Remaining int
}

type BurnDay struct {
	Day       string
	Scope     *int
	Remaining *int
	Ideal     float64
}

func HasBurndown(sp *Sprint) bool { return sp.StartDate != "" && sp.State != "planned" }

// Points cover the whole board, so for a reader with hidden projects the days are computed from visible issues.
func SprintBurndown(ctx context.Context, r SprintRepo, id int64, seesAll bool, today string) ([]BurnDay, error) {
	sp, err := LoadSprint(ctx, r, id)
	if err != nil || !HasBurndown(sp) {
		return nil, err
	}
	if seesAll {
		pts, err := r.BurndownPoints(ctx, id)
		if err != nil {
			return nil, err
		}
		return Burndown(sp, pts, today), nil
	}
	ts, err := r.BurndownTasks(ctx, id)
	if err != nil {
		return nil, err
	}
	pts, total := visibleBurn(sp, ts)
	own := *sp
	own.Committed = &total
	return Burndown(&own, pts, today), nil
}

// DoneAt is empty when the closing moment is unknown.
type BurnTask struct {
	Points int
	Done   bool
	DoneAt string
}

// The scope is constant, the remainder drops on the day an issue closes.
func visibleBurn(sp *Sprint, ts []BurnTask) ([]BurnPoint, int) {
	day := func(at string) string {
		t, err := time.Parse(TimeLayout, at)
		if err != nil {
			return sp.StartDate
		}
		return max(t.In(time.Local).Format(DateLayout), sp.StartDate)
	}
	total := 0
	burnt := map[string]int{sp.StartDate: 0}
	for _, t := range ts {
		total += t.Points
		if t.Done {
			burnt[day(t.DoneAt)] += t.Points
		}
	}
	days := make([]string, 0, len(burnt))
	for d := range burnt {
		days = append(days, d)
	}
	slices.Sort(days)
	left := total
	pts := make([]BurnPoint, 0, len(days))
	for _, d := range days {
		left -= burnt[d]
		pts = append(pts, BurnPoint{Day: d, Scope: total, Remaining: left})
	}
	return pts, total
}

// A day without a record inherits the previous one.
func Burndown(sp *Sprint, pts []BurnPoint, today string) []BurnDay {
	end := sp.EndDate
	last := today
	if sp.State == "closed" && sp.CompletedAt != "" {
		if t, err := time.Parse(TimeLayout, sp.CompletedAt); err == nil {
			last = t.In(time.Local).Format(DateLayout)
		}
	}
	if end == "" || last > end {
		end = max(last, sp.StartDate)
	}
	rec := map[string]BurnPoint{}
	for _, p := range pts {
		rec[p.Day] = p
	}
	start, _ := time.Parse(DateLayout, sp.StartDate)
	stop, _ := time.Parse(DateLayout, end)
	n := int(stop.Sub(start).Hours()/24) + 1
	if n > 400 {
		n = 400
	}
	committed := 0
	if sp.Committed != nil {
		committed = *sp.Committed
	}
	out := make([]BurnDay, 0, n)
	var cur *BurnPoint
	for i := 0; i < n; i++ {
		d := start.AddDate(0, 0, i).Format(DateLayout)
		bd := BurnDay{Day: d}
		if n > 1 {
			bd.Ideal = float64(committed) * float64(n-1-i) / float64(n-1)
		}
		if p, ok := rec[d]; ok {
			pp := p
			cur = &pp
		}
		if d <= last && cur != nil {
			sc, rm := cur.Scope, cur.Remaining
			bd.Scope, bd.Remaining = &sc, &rm
		}
		out = append(out, bd)
	}
	return out
}

type HistMember struct {
	SprintID, TaskID int64
	Points           *int
	Category         string
}

func (m HistMember) Done() bool { return m.Category == "done" }

func (m HistMember) Cancelled() bool { return m.Category == "cancelled" }

func (m HistMember) Open() bool { return !m.Done() && !m.Cancelled() }

// Only what the principal sees; cancelled ones do not count.
func ApplyHist(sp *Sprint, ms []HistMember) {
	sp.Tasks, sp.Done, sp.Points, sp.DonePoints, sp.Unestimated = 0, 0, 0, 0, 0
	for _, m := range ms {
		if m.Cancelled() {
			continue
		}
		sp.Tasks++
		pts := 0
		if m.Points != nil {
			pts = *m.Points
		} else {
			sp.Unestimated++
		}
		sp.Points += pts
		if m.Done() {
			sp.Done++
			sp.DonePoints += pts
		}
	}
}

const (
	SprintDone      = "done"
	SprintCarried   = "carried_over" // unfinished: moved to another sprint or the backlog
	SprintCancelled = "cancelled"
)

// By the category frozen at completion.
func (m HistMember) Outcome() string {
	switch {
	case m.Done():
		return SprintDone
	case m.Cancelled():
		return SprintCancelled
	}
	return SprintCarried
}

type TaskSprint struct {
	ID          int64
	Name, State string
	Outcome     string
	Points      *int
}

// An issue done in a closed sprint is not added twice.
func SprintPath(past []TaskSprint, t *Task) []TaskSprint {
	if t.SprintID == nil || slices.ContainsFunc(past, func(p TaskSprint) bool { return p.ID == *t.SprintID }) {
		return past
	}
	return append(slices.Clip(past), TaskSprint{ID: *t.SprintID, Name: t.SprintName, State: t.SprintState})
}
