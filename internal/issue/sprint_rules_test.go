package issue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

func sp(s string) *string { return &s }
func ip(n int) *int       { return &n }

func errKey(err error) string {
	if err == nil {
		return ""
	}
	return i18n.ErrKey(err)
}

func TestCheckSprintName(t *testing.T) {
	long := strings.Repeat("я", SprintNameMax)
	for _, c := range []struct {
		in, want, key string
	}{
		{"  Sprint 5 ", "Sprint 5", ""},
		{long, long, ""},
		{"", "", "err.sprint.empty_name"},
		{"   ", "", "err.sprint.empty_name"},
		{long + "я", "", "err.sprint.name_long"},
		{"42", "", "err.sprint.name_digits"},
		{"#7", "", "err.sprint.name_digits"},
		{"Next", "", "err.sprint.name_reserved"},
		{"backlog", "", "err.sprint.name_reserved"},
		{"—", "", "err.sprint.name_reserved"},
		{"0", "", "err.sprint.name_digits"},
	} {
		got, err := CheckSprintName(c.in)
		if got != c.want || errKey(err) != c.key {
			t.Errorf("%q: имя %q, отказ %q; ждали %q, %q", c.in, got, errKey(err), c.want, c.key)
		}
	}
}

func TestSprintChanges(t *testing.T) {
	base := func() *Sprint {
		return &Sprint{Goal: "цель", StartDate: "2026-12-01", EndDate: "2026-12-10", Capacity: ip(8)}
	}
	for _, c := range []struct {
		name    string
		in      SprintInput
		key     string
		changes int
		check   func(*Sprint) bool
	}{
		{"ничего", SprintInput{}, "", 0, nil},
		{"та же цель с пробелами", SprintInput{Goal: sp("  цель ")}, "", 0, nil},
		{"новая цель", SprintInput{Goal: sp("другая")}, "", 1, func(s *Sprint) bool { return s.Goal == "другая" }},
		{"цель слишком длинная", SprintInput{Goal: sp(strings.Repeat("x", 2001))}, "err.sprint.goal_long", 0, nil},
		{"даты", SprintInput{StartDate: sp("2026-12-02"), EndDate: sp("2026-12-12")}, "", 2, func(s *Sprint) bool { return s.StartDate == "2026-12-02" }},
		{"снять конец", SprintInput{EndDate: sp("")}, "", 1, func(s *Sprint) bool { return s.EndDate == "" }},
		{"плохая дата", SprintInput{EndDate: sp("вчера")}, "err.sprint.date", 0, nil},
		{"начало после конца", SprintInput{StartDate: sp("2026-12-11")}, "err.sprint.start_after_end", 0, nil},
		{"ёмкость", SprintInput{Capacity: ip(13)}, "", 1, func(s *Sprint) bool { return *s.Capacity == 13 }},
		{"ёмкость та же", SprintInput{Capacity: ip(8)}, "", 0, nil},
		{"ёмкость снять", SprintInput{Capacity: ip(0)}, "", 1, func(s *Sprint) bool { return s.Capacity == nil }},
		{"ёмкость вне предела", SprintInput{Capacity: ip(1001)}, "err.sprint.capacity", 0, nil},
		{"ёмкость отрицательная", SprintInput{Capacity: ip(-1)}, "err.sprint.capacity", 0, nil},
	} {
		s := base()
		ch, err := SprintChanges(s, c.in)
		if errKey(err) != c.key || len(ch) != c.changes {
			t.Errorf("%s: отказ %q, изменений %d; ждали %q, %d", c.name, errKey(err), len(ch), c.key, c.changes)
		}
		if c.check != nil && !c.check(s) {
			t.Errorf("%s: поля не перенесены: %+v", c.name, s)
		}
	}
}

func TestCheckRunningEdit(t *testing.T) {
	run := &Sprint{Name: "S", State: "active", StartDate: "2026-12-01", EndDate: "2026-12-10"}
	for _, c := range []struct {
		name string
		sp   *Sprint
		in   SprintInput
		key  string
	}{
		{"запланированный свободен", &Sprint{State: "planned"}, SprintInput{StartDate: sp("2030-01-01"), EndDate: sp("")}, ""},
		{"то же начало", run, SprintInput{StartDate: sp(" 2026-12-01")}, ""},
		{"другое начало", run, SprintInput{StartDate: sp("2026-12-02")}, "err.sprint.start_locked"},
		{"снять конец", run, SprintInput{EndDate: sp(" ")}, "err.sprint.need_end"},
		{"новый конец", run, SprintInput{EndDate: sp("2026-12-20")}, ""},
	} {
		if got := errKey(CheckRunningEdit(c.sp, c.in)); got != c.key {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.key)
		}
	}
}

func TestStartDates(t *testing.T) {
	for _, c := range []struct {
		name, start, end, start2, end2, key string
	}{
		{"без дат", "", "", "2026-12-05", "2026-12-19", ""},
		{"старт в будущем — сегодня", "2026-12-20", "", "2026-12-05", "2026-12-19", ""},
		{"старт в прошлом остаётся", "2026-12-01", "2026-12-08", "2026-12-01", "2026-12-08", ""},
		{"конец раньше сегодняшнего начала", "", "2026-11-20", "2026-12-05", "2026-11-20", "err.sprint.end_before_start"},
	} {
		s := &Sprint{StartDate: c.start, EndDate: c.end}
		err := StartDates(s, "2026-12-05")
		if errKey(err) != c.key || s.StartDate != c.start2 || s.EndDate != c.end2 {
			t.Errorf("%s: %s..%s, отказ %q; ждали %s..%s, %q", c.name, s.StartDate, s.EndDate, errKey(err), c.start2, c.end2, c.key)
		}
	}
}

func TestContinuedName(t *testing.T) {
	never := func(string) (bool, error) { return false, nil }
	busy := func(names ...string) func(string) (bool, error) {
		return func(n string) (bool, error) {
			for _, b := range names {
				if b == n {
					return true, nil
				}
			}
			return false, nil
		}
	}
	long := strings.Repeat("я", SprintNameMax)
	got, err := ContinuedName(long, never)
	if err != nil || len([]rune(got)) > SprintNameMax || !strings.HasSuffix(got, "… (continued)") {
		t.Errorf("длинное имя: %q, %v", got, err)
	}
	for _, c := range []struct {
		taken func(string) (bool, error)
		want  string
	}{
		{never, "S (continued)"},
		{busy("S (continued)"), "S (continued 2)"},
		{busy("S (continued)", "S (continued 2)", "S (continued 3)"), "S (continued 4)"},
	} {
		if got, err := ContinuedName("S", c.taken); err != nil || got != c.want {
			t.Errorf("%q, %v; ждали %q", got, err, c.want)
		}
	}
	boom := errors.New("база")
	if _, err := ContinuedName("S", func(string) (bool, error) { return false, boom }); !errors.Is(err, boom) {
		t.Errorf("ошибка чтения потеряна: %v", err)
	}
}

func TestParseTailChoice(t *testing.T) {
	for in, want := range map[string]TailChoice{
		"": TailAsk, "  ": TailAsk, "backlog": TailBacklog, "NONE": TailBacklog, "next": TailNext, " New ": TailNew,
		"3": TailExplicit, "0": TailExplicit, "-": TailExplicit, "Sprint 4": TailExplicit, "active": TailExplicit,
	} {
		if got := ParseTailChoice(in); got != want {
			t.Errorf("%q: %v, ждали %v", in, got, want)
		}
	}
}

func TestTailRefusals(t *testing.T) {
	s := &Sprint{ID: 1, Name: "S"}
	open := []Ref{{ID: 5}, {ID: 6}}
	err := AskTail(s, open, nil)
	var ce *ConfirmError
	if !errors.As(err, &ce) || ce.Count != 2 || len(ce.Tasks) != 2 || !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("AskTail: %v", err)
	}
	if !strings.Contains(AskTail(s, open, &Sprint{Name: "Next"}).Error(), "Next") {
		t.Error("подсказка не называет ближайший спринт")
	}
	if errKey(CheckTailTarget(&Sprint{Name: "A", State: "active"})) != "err.sprint.not_planned" || CheckTailTarget(&Sprint{State: "planned"}) != nil {
		t.Error("CheckTailTarget")
	}
	if errKey(CheckDeletable(&Sprint{State: "active"})) != "err.sprint.delete_running" || CheckDeletable(&Sprint{State: "planned"}) != nil {
		t.Error("CheckDeletable")
	}
	for _, c := range []struct {
		tasks   int
		confirm int
		refused bool
	}{{0, 0, false}, {0, 5, false}, {3, 0, true}, {3, 2, true}, {3, 3, false}} {
		err := AskDeleteConfirm(s, make([]Ref, c.tasks), c.confirm)
		if (err != nil) != c.refused {
			t.Errorf("задач %d, подтверждение %d: %v", c.tasks, c.confirm, err)
		}
	}
}

type fakeNames struct {
	count int
	taken map[string]bool
}

func (f fakeNames) SprintCount(ctx context.Context) (int, error) { return f.count, nil }
func (f fakeNames) SprintNameTaken(ctx context.Context, n string, _ int64) (bool, error) {
	return f.taken[n], nil
}

func TestNextSprintName(t *testing.T) {
	if got := NextSprintName(context.Background(), fakeNames{count: 2}); got != "Sprint 3" {
		t.Errorf("%q", got)
	}
	// После удаления запланированного счёт совпал бы с занятым именем.
	if got := NextSprintName(context.Background(), fakeNames{count: 2, taken: map[string]bool{"Sprint 3": true, "Sprint 4": true}}); got != "Sprint 5" {
		t.Errorf("%q", got)
	}
}

func TestSprintDetachedEvent(t *testing.T) {
	if e := SprintDetached("S", i18n.M{}); e.Key != "ev.sprint_detached" || len(e.Args) != 1 {
		t.Errorf("%+v", e)
	}
	if e := SprintDetached("S", Ev("ev.x")); e.Key != "ev.sprint_detached_why" || len(e.Args) != 2 {
		t.Errorf("%+v", e)
	}
}

// Сценарии без базы: решения идут по порту в памяти, записи копятся списком вызовов.

type fakeSprintTx struct {
	SprintTx
	calls   []string
	sprints map[int64]*Sprint
	tasks   map[int64][]Ref // спринт → задачи
	planned *Sprint
	wf      *workflow.Workflow
	events  []*EntryAppended
}

func (f *fakeSprintTx) call(format string, a ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
}
func (f *fakeSprintTx) Author(a string) string { return a }
func (f *fakeSprintTx) Today() string          { return "2026-12-05" }
func (f *fakeSprintTx) Sprint(ctx context.Context, id int64) (*Sprint, error) {
	if s := f.sprints[id]; s != nil {
		c := *s
		return &c, nil
	}
	return nil, i18n.NotFound("err.nf.sprint_id", id)
}
func (f *fakeSprintTx) SprintTasks(ctx context.Context, id int64, open bool) ([]Ref, error) {
	var out []Ref
	for _, r := range f.tasks[id] {
		if !open || r.Category != "done" {
			out = append(out, r)
		}
	}
	if out == nil {
		out = []Ref{}
	}
	return out, nil
}
func (f *fakeSprintTx) NextPlanned(context.Context, int64) (*Sprint, error) { return f.planned, nil }
func (f *fakeSprintTx) SnapBurndown(ctx context.Context) error              { f.call("snap"); return nil }
func (f *fakeSprintTx) Freeze(ctx context.Context, id int64) error {
	f.call("freeze %d", id)
	return nil
}
func (f *fakeSprintTx) MoveTask(ctx context.Context, t int64, to *int64) error {
	if to == nil {
		f.call("move %d backlog", t)
	} else {
		f.call("move %d %d", t, *to)
	}
	return nil
}
func (f *fakeSprintTx) SetStatus(ctx context.Context, t int64, st string) error {
	f.call("status %d %s", t, st)
	return nil
}
func (f *fakeSprintTx) Close(ctx context.Context, id int64, scope int) error {
	f.call("close %d %d", id, scope)
	return nil
}
func (f *fakeSprintTx) Audit(ctx context.Context, _, subject string, e i18n.M) error {
	f.call("audit %s %s", subject, e.Key)
	return nil
}
func (f *fakeSprintTx) ProjectOf(context.Context, int64) (string, error) { return "p", nil }
func (f *fakeSprintTx) ProjectWorkflowID(context.Context, string) (int64, bool, error) {
	return f.wf.ID, true, nil
}
func (f *fakeSprintTx) DefaultWorkflowID(ctx context.Context) (int64, error) { return f.wf.ID, nil }
func (f *fakeSprintTx) Workflow(context.Context, int64) (*workflow.Workflow, bool, error) {
	return f.wf, true, nil
}
func (f *fakeSprintTx) Emit(ctx context.Context, e Event) error {
	f.events = append(f.events, e.(*EntryAppended))
	return nil
}
func (f *fakeSprintTx) DetachAll(ctx context.Context, id int64) error {
	f.call("detach %d", id)
	return nil
}
func (f *fakeSprintTx) Remove(ctx context.Context, id int64) error {
	f.call("remove %d", id)
	return nil
}
func (f *fakeSprintTx) ResolveSprint(context.Context, string) (*int64, error) { return nil, nil }

type fakeSprintRepo struct {
	tx    *fakeSprintTx
	admin bool
}

func (r fakeSprintRepo) RequireAdmin(context.Context) error {
	if !r.admin {
		return i18n.Forbidden("err.forbidden.admins_only")
	}
	return nil
}
func (r fakeSprintRepo) Write(_ context.Context, fn func(SprintTx) error) error { return fn(r.tx) }

func newFakeSprintTx() *fakeSprintTx {
	return &fakeSprintTx{sprints: map[int64]*Sprint{}, tasks: map[int64][]Ref{}}
}

func TestSprintScenariosRefuseNonAdminBeforeAnyRead(t *testing.T) {
	tx := newFakeSprintTx()
	r := fakeSprintRepo{tx: tx}
	ctx := context.Background()
	if _, err := CreateSprint(ctx, r, SprintInput{}); errKey(err) != "err.forbidden.admins_only" {
		t.Errorf("create: %v", err)
	}
	if err := UpdateSprint(ctx, r, 1, SprintInput{}); errKey(err) != "err.forbidden.admins_only" {
		t.Errorf("update: %v", err)
	}
	if err := StartSprint(ctx, r, 1, SprintInput{}); errKey(err) != "err.forbidden.admins_only" {
		t.Errorf("start: %v", err)
	}
	if _, err := CompleteSprint(ctx, r, 1, CompleteInput{}); errKey(err) != "err.forbidden.admins_only" {
		t.Errorf("complete: %v", err)
	}
	if err := DeleteSprint(ctx, r, 1, 0, ""); errKey(err) != "err.forbidden.admins_only" {
		t.Errorf("delete: %v", err)
	}
	if len(tx.calls) != 0 {
		t.Errorf("записи при отказе: %v", tx.calls)
	}
}

func TestCompleteSprintOrder(t *testing.T) {
	ctx := context.Background()
	active := &Sprint{ID: 1, Name: "S1", State: "active", Points: 8, DonePoints: 3}
	next := &Sprint{ID: 2, Name: "S2", State: "planned"}
	mk := func() (*fakeSprintTx, fakeSprintRepo) {
		tx := newFakeSprintTx()
		tx.sprints[1], tx.sprints[2] = active, next
		tx.planned = next
		tx.tasks[1] = []Ref{{ID: 10, Category: "done"}, {ID: 11, Category: "active", Status: "ready"}}
		return tx, fakeSprintRepo{tx: tx, admin: true}
	}

	tx, r := mk()
	if _, err := CompleteSprint(ctx, r, 1, CompleteInput{}); errKey(err) != "err.sprint.unfinished_choose" {
		t.Fatalf("без выбора: %v", err)
	}
	if got := strings.Join(tx.calls, ";"); got != "snap" {
		t.Errorf("до отказа пишется только точка burndown, а не %q", got)
	}

	tx, r = mk()
	res, err := CompleteSprint(ctx, r, 1, CompleteInput{MoveTo: "next", Author: "a"})
	if err != nil || res.MovedTo != "S2" || len(res.Moved) != 1 {
		t.Fatalf("перенос в next: %+v, %v", res, err)
	}
	want := "snap;freeze 1;move 11 2;close 1 8;audit sprint:1 au.sprint_done"
	if got := strings.Join(tx.calls, ";"); got != want {
		t.Errorf("порядок записей: %q, ждали %q", got, want)
	}
	if len(tx.events) != 1 || tx.events[0].Task != 11 || tx.events[0].Touch {
		t.Errorf("событие переноса: %+v", tx.events)
	}

	tx, r = mk()
	tx.planned = nil
	if _, err := CompleteSprint(ctx, r, 1, CompleteInput{MoveTo: "next"}); errKey(err) != "err.sprint.no_planned" {
		t.Errorf("next без запланированных: %v", err)
	}

	tx, r = mk()
	tx.sprints[1] = &Sprint{ID: 1, Name: "S1", State: "planned"}
	if _, err := CompleteSprint(ctx, r, 1, CompleteInput{MoveTo: "backlog"}); errKey(err) != "err.sprint.not_running" {
		t.Errorf("планируемый не завершают: %v", err)
	}
	tx.sprints[1] = &Sprint{ID: 1, Name: "S1", State: "closed"}
	if _, err := CompleteSprint(ctx, r, 1, CompleteInput{MoveTo: "backlog"}); errKey(err) != "err.sprint.closed_unchangeable" {
		t.Errorf("закрытый не завершают: %v", err)
	}
}

func TestDeleteSprintDecisions(t *testing.T) {
	ctx := context.Background()
	tx := newFakeSprintTx()
	tx.sprints[1] = &Sprint{ID: 1, Name: "P", State: "planned"}
	tx.sprints[2] = &Sprint{ID: 2, Name: "A", State: "active"}
	tx.tasks[1] = []Ref{{ID: 10, Category: "backlog"}, {ID: 11, Category: "backlog"}}
	r := fakeSprintRepo{tx: tx, admin: true}

	err := DeleteSprint(ctx, r, 1, 1, "a")
	var ce *ConfirmError
	if !errors.As(err, &ce) || ce.Count != 2 || len(tx.calls) != 0 {
		t.Fatalf("неверное подтверждение: %v, записи %v", err, tx.calls)
	}
	if err := DeleteSprint(ctx, r, 2, 0, "a"); errKey(err) != "err.sprint.delete_running" {
		t.Errorf("идущий: %v", err)
	}
	if err := DeleteSprint(ctx, r, 9, 0, "a"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет спринта: %v", err)
	}
	tx.wf = &workflow.Workflow{}
	if err := DeleteSprint(ctx, r, 1, 2, "a"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tx.calls, ";"); got != "detach 1;remove 1;audit sprint:1 au.sprint_deleted" {
		t.Errorf("порядок записей: %q", got)
	}
	if len(tx.events) != 2 || !tx.events[0].Touch {
		t.Errorf("события задач при удалении двигают updated_at: %+v", tx.events)
	}
}
