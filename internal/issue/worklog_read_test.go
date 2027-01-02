package issue

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

type fakeWorkRepo struct{ byID map[int64]*Worklog }

func (r fakeWorkRepo) Worklog(_ context.Context, id int64) (*Worklog, bool, error) {
	w, ok := r.byID[id]
	return w, ok, nil
}

func (r fakeWorkRepo) TaskWorklogs(_ context.Context, task int64) ([]*Worklog, error) {
	var out []*Worklog
	for _, w := range r.byID {
		if w.TaskID == task {
			out = append(out, w)
		}
	}
	return out, nil
}

type fakeTaskProjects map[int64]string

func (p fakeTaskProjects) Assignee(context.Context, int64) (string, int64, error) { return "", 0, nil }
func (p fakeTaskProjects) AuthorID(context.Context, int64) (int64, error)         { return 0, nil }
func (p fakeTaskProjects) ParentOf(context.Context, int64) (int64, error)         { return 0, nil }
func (p fakeTaskProjects) TaskLabel(context.Context, int64) string                { return "" }

func (p fakeTaskProjects) ProjectOf(_ context.Context, id int64) (string, bool, error) {
	v, ok := p[id]
	return v, ok, nil
}

// scoped == false: there is no principal.
type fakeRights struct {
	scoped     bool
	see, write map[string]bool
}

func (r fakeRights) Scoped(context.Context) bool             { return r.scoped }
func (r fakeRights) CanSee(_ context.Context, p string) bool { return r.see[p] }
func (r fakeRights) Writer(context.Context) *Principal {
	if !r.scoped {
		return nil
	}
	return legacyPrincipal(r.see, r.write)
}

func TestWorklogRightsFollowTaskProject(t *testing.T) {
	ctx := context.Background()
	repo := fakeWorkRepo{byID: map[int64]*Worklog{7: {ID: 7, TaskID: 1}, 8: {ID: 8, TaskID: 2}, 9: {ID: 9, TaskID: 3}}}
	tasks := fakeTaskProjects{1: "a", 2: "b", 3: "c"}
	rights := fakeRights{scoped: true, see: map[string]bool{"a": true, "b": true}, write: map[string]bool{"a": true}}
	free := fakeRights{}

	for name, c := range map[string]struct {
		got  error
		want string
	}{
		"запись в свою": {CheckTask(ctx, tasks, rights, 1, PermEdit), ""},
		"читатель":      {CheckTask(ctx, tasks, rights, 2, PermEdit), "err.forbidden.task_perm"},
		"невидимая":     {CheckTask(ctx, tasks, rights, 3, PermEdit), "err.nf.issue_id"},
		"нет задачи":    {CheckTask(ctx, tasks, rights, 99, PermEdit), "err.nf.issue_id"},
		"без принципала задачу не ищут": {CheckTask(ctx, tasks, free, 99, PermEdit), ""},
		"запись работы читателя":        {second(CheckWorklogDelete(ctx, repo, tasks, rights, 8, "", false)), "err.forbidden.task_perm"},
		"нет записи — отказ по номеру":  {second(CheckWorklogDelete(ctx, repo, tasks, rights, 99, "", false)), "err.nf.ref"},
		"без принципала записи не ищут": {second(CheckWorklogDelete(ctx, repo, tasks, free, 99, "", false)), ""},
	} {
		got := ""
		if c.got != nil {
			got = i18n.ErrKey(c.got)
		}
		if got != c.want {
			t.Errorf("%s: отказ %q, ждали %q", name, got, c.want)
		}
	}

	if _, err := LoadWorklog(ctx, repo, tasks, rights, 9); i18n.ErrKey(err) != "err.nf.ref" {
		t.Errorf("запись невидимой задачи: %v", err)
	}
	if _, err := LoadWorklog(ctx, repo, tasks, rights, 99); i18n.ErrKey(err) != "err.nf.ref" {
		t.Errorf("нет записи под принципалом: %v", err)
	}
	if _, err := LoadWorklog(ctx, repo, tasks, free, 99); i18n.ErrKey(err) != "err.nf.worklog" {
		t.Errorf("нет записи без принципала: %v", err)
	}
	if w, err := LoadWorklog(ctx, repo, tasks, rights, 7); err != nil || w.ID != 7 {
		t.Errorf("своя запись: %v %v", w, err)
	}
	if _, err := TaskWorklogs(ctx, repo, tasks, rights, 3); i18n.ErrKey(err) != "err.nf.issue_id" {
		t.Errorf("журнал невидимой задачи: %v", err)
	}
	if ws, err := TaskWorklogs(ctx, repo, tasks, rights, 2); err != nil || len(ws) != 1 {
		t.Errorf("журнал видимой задачи: %v %v", ws, err)
	}
}

type fakeWorkUnits struct {
	task    WorkTask
	remain  **int
	inserts int
	events  int
	deleted bool
	byID    map[int64]*Worklog
}

func (u *fakeWorkUnits) Write(_ context.Context, fn func(WorklogUnit) error) error { return fn(u) }
func (u *fakeWorkUnits) WorklogTx() WorklogTx                                      { return u }
func (u *fakeWorkUnits) Emit(context.Context, Event) error                         { u.events++; return nil }
func (u *fakeWorkUnits) WorkTask(context.Context, int64) (WorkTask, error)         { return u.task, nil }
func (u *fakeWorkUnits) SetRemaining(_ context.Context, _ int64, m *int) error {
	*u.remain = m
	return nil
}
func (u *fakeWorkUnits) Worklog(_ context.Context, id int64) (*Worklog, bool, error) {
	w, ok := u.byID[id]
	return w, ok, nil
}
func (u *fakeWorkUnits) TaskWorklogs(context.Context, int64) ([]*Worklog, error) { return nil, nil }
func (u *fakeWorkUnits) InsertWorklog(_ context.Context, _ int64, _ string, _ int, _, _ string, d *int) (int64, error) {
	u.inserts++
	return 1, nil
}
func (u *fakeWorkUnits) DeleteWorklog(context.Context, int64) error { u.deleted = true; return nil }

func TestLogWorkReducesRemaining(t *testing.T) {
	ctx := context.Background()
	left := 120
	var got *int
	u := &fakeWorkUnits{task: WorkTask{Project: "a", Handle: "A-1", Remaining: &left, Explicit: &left}, remain: &got}
	if _, err := LogWork(ctx, u, 1, LogWorkInput{Time: "30m", Author: "claude-a"}, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != 90 || u.inserts != 1 || u.events != 1 {
		t.Fatalf("остаток %v, записей %d, событий %d", got, u.inserts, u.events)
	}
	for name, in := range map[string]LogWorkInput{
		"оба":     {Time: "1h", Hours: 1},
		"будущее": {Time: "1h", Day: "2026-12-15"},
		"ноль":    {},
	} {
		if _, err := LogWork(ctx, u, 1, in, "2026-12-14"); err == nil {
			t.Errorf("%s: отказа нет", name)
		}
	}
	if u.inserts != 1 {
		t.Fatalf("отказ после проверок не должен открывать единицу работы: записей %d", u.inserts)
	}
	u.task.Archived = true
	if _, err := LogWork(ctx, u, 1, LogWorkInput{Time: "1h"}, "2026-12-14"); i18n.ErrKey(err) != "err.worklog.archived" {
		t.Fatalf("архивный проект: %v", err)
	}
}

func TestDeleteWorklogReturnsDelta(t *testing.T) {
	ctx := context.Background()
	delta, left := 30, 90
	var got *int
	u := &fakeWorkUnits{task: WorkTask{Project: "a", Handle: "A-1", Explicit: &left}, remain: &got,
		byID: map[int64]*Worklog{5: {ID: 5, TaskID: 1, Author: "claude-a", Minutes: 30, Day: "2026-12-14", Delta: &delta}}}
	if err := DeleteWorklog(ctx, u, 5, "claude-b", false); i18n.ErrKey(err) != "err.forbidden.worklog_other" || u.deleted {
		t.Fatalf("чужая запись по токену: %v", err)
	}
	if err := DeleteWorklog(ctx, u, 99, "claude-a", false); i18n.ErrKey(err) != "err.nf.worklog" {
		t.Fatalf("нет записи: %v", err)
	}
	if err := DeleteWorklog(ctx, u, 5, "claude-a", false); err != nil || !u.deleted || got == nil || *got != 120 {
		t.Fatalf("своя запись: ошибка %v, остаток %v", err, got)
	}
}

func second(_ bool, err error) error { return err }
