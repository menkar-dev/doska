package issue

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// What is not set panics on the nil interface.
type updTx struct {
	Tx
	calls    []string
	wfs      map[int64]*workflow.Workflow
	projects map[string]*workflow.Workflow // not in the map means not found
	archived map[string]bool
	sprints  map[string]int64 // closed ones are in closedSprints
	closed   map[string]bool
	lastBy   string
	cfg      map[string]ChecklistCfg
	items    map[string][]ChecklistItemState
	parentOf int64
	cfgOf    map[string]map[string]ChecklistCfg // by project, instead of cfg
}

func (*updTx) ScreenRows(context.Context) ([]ScreenRow, error) { return nil, nil }

func (*updTx) Types(context.Context) (Types, error) { return StandardTypes, nil }

func (*updTx) ProjectTypes(context.Context, string) (ProjectTypes, error) { return ProjectTypes{}, nil }

func (f *updTx) call(n string) { f.calls = append(f.calls, n) }

func (f *updTx) Author(a string) string  { return a }
func (f *updTx) Stamp() string           { return "2026-12-01T10:00:00.000Z" }
func (f *updTx) Extensions() RuleSession { return nil }
func (f *updTx) LastAuthor(context.Context, int64) string {
	f.call("last_author")
	return f.lastBy
}
func (f *updTx) Workflow(ctx context.Context, id int64) (*workflow.Workflow, bool, error) {
	w := f.wfs[id]
	return w, w != nil, nil
}
func (f *updTx) ProjectWorkflowID(ctx context.Context, p string) (int64, bool, error) {
	f.call("workflow")
	if w := f.projects[p]; w != nil {
		return w.ID, true, nil
	}
	return 0, false, nil
}
func (f *updTx) DefaultWorkflowID(ctx context.Context) (int64, error) {
	f.call("workflow")
	return 1, nil
}
func (f *updTx) ProjectWritable(ctx context.Context, p string) error {
	f.call("project")
	if p != "" && f.projects[p] == nil {
		return i18n.Invalid("err.project.unknown", p)
	}
	if f.archived[p] {
		return i18n.Invalid("err.project.archived", p)
	}
	return nil
}
func (f *updTx) NextSeq(context.Context, string) (*int64, error) {
	f.call("claim:seq")
	n := int64(7)
	return &n, nil
}
func (f *updTx) KeyOf(ctx context.Context, p string, _ *int64) (string, error)  { return "X-7", nil }
func (f *updTx) RememberKey(context.Context, string, int64) error               { f.call("claim:key"); return nil }
func (f *updTx) ResolveVersion(context.Context, string, string) (*int64, error) { return nil, nil }
func (f *updTx) OpenVersion(context.Context, *int64) error                      { return nil }
func (f *updTx) VersionName(context.Context, int64) string                      { return "1.0" }
func (f *updTx) SprintName(ctx context.Context, id int64) string                { return "Sprint" }
func (f *updTx) ResolveSprint(ctx context.Context, ref string) (*int64, bool, error) {
	f.call("sprint")
	switch ref {
	case "next":
		return nil, true, nil
	case "", "backlog":
		return nil, false, nil
	}
	id, ok := f.sprints[ref]
	if !ok {
		return nil, false, i18n.Invalid("err.sprint.not_found_list", ref, "")
	}
	if f.closed[ref] {
		return nil, false, i18n.Invalid("err.sprint.closed_add", id)
	}
	return &id, false, nil
}
func (f *updTx) Tags(context.Context, int64) ([]string, error) { return nil, nil }
func (f *updTx) EnsureLabels(context.Context, []string, bool, string) error {
	f.call("claim:labels")
	return nil
}
func (f *updTx) ResolveRef(context.Context, string) (int64, error) { return 99, nil }
func (f *updTx) ParentOf(context.Context, int64) (int64, error)    { return f.parentOf, nil }
func (f *updTx) ChecklistFields(_ context.Context, project string) (map[string]ChecklistView, error) {
	f.call("checklists")
	out := map[string]ChecklistView{}
	for _, k := range []string{FieldDoR, FieldDoD} {
		out[k] = ChecklistView{Name: k[3:], ChecklistCfg: ChecklistCfg{Mode: "none"}}
	}
	cfg := f.cfg
	if f.cfgOf != nil {
		cfg = f.cfgOf[project]
	}
	for k, c := range cfg {
		out[k] = ChecklistView{Name: k[3:], ChecklistCfg: c}
	}
	return out, nil
}
func (f *updTx) ChecklistItems(ctx context.Context, _, field string) ([]ChecklistItemState, error) {
	return f.items[field], nil
}

func strictWF() *workflow.Workflow {
	return &workflow.Workflow{ID: 1, Name: "Strict", Statuses: []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog"},
		{Key: "ready", Label: "To Do", Category: "active", Queue: true},
		{Key: "doing", Label: "Doing", Category: "active"},
		{Key: "done", Label: "Done", Category: "done"},
	}, Transitions: []workflow.Transition{
		{From: "todo", To: "ready"}, {From: "ready", To: "todo"}, {From: "ready", To: "doing"},
		{From: "doing", To: "ready"}, {From: "doing", To: "done"}, {From: "done", To: "ready"},
	}}
}

func kanbanWF() *workflow.Workflow {
	return &workflow.Workflow{ID: 2, Name: "Kanban", Statuses: []workflow.WStatus{
		{Key: "new", Label: "New", Category: "backlog"},
		{Key: "work", Label: "Work", Category: "active"},
		{Key: "fin", Label: "Finished", Category: "done"},
	}, Transitions: []workflow.Transition{{From: "new", To: "work"}, {From: "work", To: "fin"}}}
}

func freeWF() *workflow.Workflow {
	return &workflow.Workflow{ID: 3, Name: "Free", Statuses: []workflow.WStatus{
		{Key: "open", Label: "Open", Category: "backlog"},
		{Key: "wip", Label: "Wip", Category: "active"},
		{Key: "closed", Label: "Closed", Category: "done"},
	}}
}

// no queue: To Do is the backlog outside a sprint and the queue inside one
func flatWF() *workflow.Workflow {
	return &workflow.Workflow{ID: 4, Name: "Flat", Statuses: []workflow.WStatus{
		{Key: "to_do", Label: "To Do", Category: "backlog"},
		{Key: "busy", Label: "Busy", Category: "active"},
		{Key: "over", Label: "Over", Category: "done"},
	}, Transitions: []workflow.Transition{{From: "to_do", To: "busy"}, {From: "busy", To: "to_do"}, {From: "busy", To: "over"}, {From: "over", To: "to_do"}}}
}

// the own columns of a simple project
func ownWF() *workflow.Workflow {
	return &workflow.Workflow{ID: 5, Name: "sim (simple)", Project: "sim", Statuses: []workflow.WStatus{
		{Key: "first", Label: "First", Category: "backlog"},
		{Key: "second", Label: "Second", Category: "active"},
	}}
}

func newUpdTx() *updTx {
	s, k, f, flat, own := strictWF(), kanbanWF(), freeWF(), flatWF(), ownWF()
	return &updTx{
		wfs:      map[int64]*workflow.Workflow{1: s, 2: k, 3: f, 4: flat, 5: own},
		projects: map[string]*workflow.Workflow{"infra": s, "kan": k, "fre": f, "old": s, "nq": flat, "sim": own},
		archived: map[string]bool{"old": true},
		sprints:  map[string]int64{"A": 10, "B": 11, "Closed": 12},
		closed:   map[string]bool{"Closed": true},
		lastBy:   "someone",
	}
}

func taskIn(status, category string) State {
	label := map[string]string{"todo": "Backlog", "ready": "To Do", "doing": "Doing", "done": "Done", "new": "New", "work": "Work", "fin": "Finished"}[status]
	return State{ID: 5, Key: "INF-5", Type: "task", Title: "t", Status: status, StatusLabel: label, Category: category,
		Project: "infra", Priority: 2, WorkflowID: 1, UpdatedAt: "2026-11-01T00:00:00.000Z"}
}

// open to closed passes both DoR and DoD
func freTask(status, category string) State {
	st := taskIn(status, category)
	st.Project, st.WorkflowID, st.Key = "fre", 3, "FRE-5"
	st.StatusLabel = map[string]string{"open": "Open", "wip": "Wip", "closed": "Closed"}[status]
	return st
}

func flatTask(status, category string) State {
	st := taskIn(status, category)
	st.Project, st.WorkflowID, st.Key = "nq", 4, "NQ-5"
	st.StatusLabel = map[string]string{"to_do": "To Do", "busy": "Busy", "over": "Over"}[status]
	return st
}

func str(s string) *string { return &s }
func i64(n int64) *int64   { return &n }
func i(n int) *int         { return &n }

// the key is the code of the answer
func TestDecideRefusals(t *testing.T) {
	inSprint := func(st State, state string) State {
		st.SprintID, st.SprintName, st.SprintState = i64(10), "A", state
		return st
	}
	archived := taskIn("todo", "backlog")
	archived.Project, archived.ProjectArchived = "old", true
	closedSprintDone := inSprint(taskIn("done", "done"), "closed")
	kanTask := func(status, category string) State {
		s := taskIn(status, category)
		s.Project, s.WorkflowID = "kan", 2
		return s
	}
	simTask := taskIn("second", "active")
	simTask.Project, simTask.WorkflowID, simTask.StatusLabel = "sim", 5, "Second"

	cases := []struct {
		name string
		cur  State
		p    Patch
		key  string
	}{
		{"stale", taskIn("todo", "backlog"), Patch{IfUpdatedAt: "2020-01-01"}, "err.conflict.stale"},
		{"empty title", taskIn("todo", "backlog"), Patch{Title: str(" ")}, "err.task.empty_title"},
		{"bad priority", taskIn("todo", "backlog"), Patch{Priority: str("urgent")}, "err.task.priority"},
		{"bad estimate", taskIn("todo", "backlog"), Patch{Points: i(4)}, "err.task.estimate"},
		{"start after due", taskIn("todo", "backlog"), Patch{Start: str("2026-12-09"), Due: str("2026-12-01")}, "err.task.start_after_due"},
		{"unknown type", taskIn("todo", "backlog"), Patch{Type: str("saga")}, "err.type.unknown"},
		{"transition refused", taskIn("todo", "backlog"), Patch{Status: str("done")}, "err.wf.transition"},
		{"unknown status", taskIn("todo", "backlog"), Patch{Status: str("nope")}, "err.wf.status_unknown"},
		{"unknown sprint", taskIn("todo", "backlog"), Patch{Sprint: str("zzz")}, "err.sprint.not_found_list"},
		{"closed sprint", taskIn("todo", "backlog"), Patch{Sprint: str("Closed")}, "err.sprint.closed_add"},
		{"mark from doing", taskIn("doing", "active"), Patch{Sprint: str("next")}, "err.sprint.move_first"},
		{"mark closed", taskIn("done", "done"), Patch{Sprint: str("next")}, "err.sprint.next_closed"},
		{"finished stays in active sprint", inSprint(taskIn("done", "done"), "active"), Patch{Sprint: str("backlog")}, "err.sprint.finished_stays"},
		{"close and leave active sprint", inSprint(taskIn("doing", "active"), "active"), Patch{Status: str("done"), Sprint: str("backlog")}, "err.task.in_active_sprint"},
		{"backlog status into sprint", taskIn("ready", "active"), Patch{Status: str("todo"), Sprint: str("A")}, "err.task.sprint_status"},
		{"closed sprint move", closedSprintDone, Patch{Sprint: str("B")}, "err.task.completed_sprint_move"},
		{"closed sprint project", closedSprintDone, Patch{Project: str("fre")}, "err.task.closed_sprint_move"},
		{"closed sprint estimate", closedSprintDone, Patch{Points: i(8)}, "err.task.closed_sprint_estimate"},
		{"project unknown", taskIn("todo", "backlog"), Patch{Project: str("nope")}, "err.project.unknown"},
		{"project archived", taskIn("todo", "backlog"), Patch{Project: str("old")}, "err.project.archived"},
		{"foreign workflow step", taskIn("doing", "active"), Patch{Project: str("kan"), Status: str("new")}, "err.task.move_project_wf"},
		{"foreign workflow unknown status", taskIn("doing", "active"), Patch{Project: str("kan"), Status: str("review")}, "err.wf.status_unknown"},
		{"move out of strict workflow", kanTask("fin", "done"), Patch{Project: str("fre"), Status: str("wip")}, "err.task.move_out_wf"},
		{"move in sprint to backlog status", inSprint(kanTask("new", "backlog"), "active"), Patch{Project: str("infra"), Status: str("todo")}, "err.task.sprint_status_new"},
		{"sprint and the first column of a simple project", simTask, Patch{Sprint: str("A"), Status: str("first")}, "err.task.sprint_status"},
		{"kanban transition", kanTask("new", "backlog"), Patch{Status: str("fin")}, "err.wf.transition"},
		{"marked with a started status", taskIn("ready", "active"), Patch{Sprint: str("next"), Status: str("doing")}, "err.sprint.next_started"},
		{"left the sprint started", inSprint(taskIn("ready", "active"), "active"), Patch{Sprint: str(""), Status: str("doing")}, "err.sprint.leave_started"},
		{"left a planned sprint started", inSprint(taskIn("doing", "active"), "planned"), Patch{Sprint: str(""), Status: str("ready")}, "err.sprint.leave_started"},
		{"opened again and left started", inSprint(taskIn("done", "done"), "active"), Patch{Sprint: str(""), Status: str("ready")}, "err.sprint.leave_started"},
		{"left the sprint and the project started", inSprint(taskIn("doing", "active"), "active"), Patch{Project: str("kan"), Sprint: str("")}, "err.sprint.leave_first"},
		{"closed into another sprint", inSprint(taskIn("doing", "active"), "active"), Patch{Sprint: str("B"), Status: str("done")}, "err.task.in_active_sprint"},
		{"done into another sprint and project", inSprint(taskIn("done", "done"), "active"), Patch{Project: str("kan"), Sprint: str("B")}, "err.sprint.finished_stays"},
		{"closed into another sprint and project", inSprint(taskIn("doing", "active"), "active"), Patch{Project: str("kan"), Sprint: str("B"), Status: str("fin")}, "err.task.in_active_sprint"},
		{"backlog inside a sprint", inSprint(taskIn("ready", "active"), "active"), Patch{Status: str("todo")}, "err.sprint.backlog_inside"},
		{"backlog inside a planned sprint", inSprint(taskIn("ready", "active"), "planned"), Patch{Status: str("todo")}, "err.sprint.backlog_inside"},
		{"archived project", archived, Patch{Title: str("новое")}, "err.task.archived_project"},
		// two refusals at once
		{"title before transition", taskIn("todo", "backlog"), Patch{Title: str(""), Status: str("done")}, "err.task.empty_title"},
		{"priority before transition", taskIn("todo", "backlog"), Patch{Priority: str("x"), Status: str("done")}, "err.task.priority"},
		{"stale before title", taskIn("todo", "backlog"), Patch{IfUpdatedAt: "x", Title: str("")}, "err.conflict.stale"},
		{"sprint before transition", taskIn("todo", "backlog"), Patch{Sprint: str("zzz"), Status: str("nope")}, "err.sprint.not_found_list"},
		{"transition before archived", func() State { s := archived; return s }(), Patch{Status: str("done")}, "err.wf.transition"},
	}
	for _, c := range cases {
		tx := newUpdTx()
		cur := c.cur
		if _, err := decide(context.Background(), tx, &cur, c.p, nil); err == nil || i18n.ErrKey(err) != c.key {
			t.Errorf("%s: ключ %q (%v), ждали %q", c.name, i18n.ErrKey(err), err, c.key)
		}
	}
}

func TestDecideChecklistRules(t *testing.T) {
	unmet := []ChecklistItemState{{ID: "a", Text: "Spec", Required: true}}
	for _, c := range []struct {
		name   string
		cur    State
		p      Patch
		cfg    map[string]ChecklistCfg
		warn   bool
		block  bool
		warned []string
	}{
		{"dor warn", taskIn("todo", "backlog"), Patch{Status: str("ready")}, map[string]ChecklistCfg{FieldDoR: {Enabled: true, Mode: "warn"}}, true, false, nil},
		{"dor ack", taskIn("todo", "backlog"), Patch{Status: str("ready"), AckWarnings: true}, map[string]ChecklistCfg{FieldDoR: {Enabled: true, Mode: "warn"}}, false, false, []string{"DoR: Spec"}},
		{"dod block", taskIn("doing", "active"), Patch{Status: str("done"), AckWarnings: true}, map[string]ChecklistCfg{FieldDoD: {Enabled: true, Mode: "block"}}, false, true, nil},
		{"off", taskIn("todo", "backlog"), Patch{Status: str("ready")}, map[string]ChecklistCfg{FieldDoR: {Enabled: false, Mode: "warn"}}, false, false, nil},
	} {
		tx := newUpdTx()
		tx.cfg = c.cfg
		tx.items = map[string][]ChecklistItemState{FieldDoR: unmet, FieldDoD: unmet}
		var warned []string
		cur := c.cur
		_, err := decide(context.Background(), tx, &cur, c.p, &warned)
		var we *WarnError
		switch {
		case c.warn && !errors.As(err, &we):
			t.Errorf("%s: ждали предупреждение, получили %v", c.name, err)
		case c.block && i18n.ErrKey(err) != "err.rules.unmet":
			t.Errorf("%s: ждали блок, получили %v", c.name, err)
		case !c.warn && !c.block && err != nil:
			t.Errorf("%s: %v", c.name, err)
		}
		if !slices.Equal(warned, c.warned) {
			t.Errorf("%s: предупреждения %v, ждали %v", c.name, warned, c.warned)
		}
	}
}

func TestDecideOutcome(t *testing.T) {
	tx := newUpdTx()
	cur := taskIn("todo", "backlog")
	d, err := decide(context.Background(), tx, &cur, Patch{Sprint: str("A")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.next.Status != "ready" || d.next.SprintID == nil || len(d.events) != 1 {
		t.Fatalf("вход в спринт ставит To Do одной записью: %+v, событий %d", d.next, len(d.events))
	}

	tx = newUpdTx()
	cur = taskIn("doing", "active")
	d, err = decide(context.Background(), tx, &cur, Patch{Status: str("done")}, nil)
	if err != nil || d.next.DoneAt == "" || len(d.effects) != 1 || d.effects[0].blockers == nil || !*d.effects[0].blockers {
		t.Fatalf("закрытие ставит done_at и сдвигает блокеры: %+v %v", d, err)
	}

	tx = newUpdTx()
	cur = taskIn("doing", "active")
	if d, err = decide(context.Background(), tx, &cur, Patch{Title: str("t")}, nil); err != nil || !d.noop {
		t.Fatalf("то же значение — ничего не поменялось: %+v %v", d, err)
	}

	tx = newUpdTx()
	cur = taskIn("doing", "active")
	d, err = decide(context.Background(), tx, &cur, Patch{Project: str("kan")}, nil)
	if err != nil || d.next.Status != "work" || d.next.Key != "X-7" || d.next.Project != "kan" {
		t.Fatalf("переезд ставит статус нового процесса и новый ключ: %+v %v", d, err)
	}

	tx = newUpdTx()
	cur = inClosed(taskIn("done", "done"))
	d, err = decide(context.Background(), tx, &cur, Patch{Status: str("ready")}, nil)
	if err != nil || d.next.SprintID != nil || len(d.events) != 2 {
		t.Fatalf("переоткрытая задача выходит из закрытого спринта: %+v %v", d, err)
	}
}

// Without a queue the backlog status holds the issues of a sprint, however the sprint and the status are named.
func TestDecideSprintWithoutQueue(t *testing.T) {
	in := func(s State, sprint int64) State {
		s.SprintID, s.SprintName, s.SprintState = i64(sprint), "A", "active"
		return s
	}
	for _, c := range []struct {
		name   string
		cur    State
		p      Patch
		status string
		sprint int64
	}{
		{"started outside, a sprint and To Do named", flatTask("busy", "active"), Patch{Sprint: str("A"), Status: str("to_do")}, "to_do", 10},
		{"started in a sprint, another sprint and To Do named", in(flatTask("busy", "active"), 10), Patch{Sprint: str("B"), Status: str("to_do")}, "to_do", 11},
		{"back to To Do inside the sprint", in(flatTask("busy", "active"), 10), Patch{Status: str("to_do")}, "to_do", 10},
		{"into a sprint as it is", flatTask("to_do", "backlog"), Patch{Sprint: str("A")}, "to_do", 10},
		{"done opened again stays in the sprint", in(flatTask("over", "done"), 10), Patch{Status: str("to_do")}, "to_do", 10},
		{"to a project of another workflow without a queue", in(flatTask("to_do", "backlog"), 10), Patch{Project: str("kan")}, "new", 10},
		{"from a workflow with a queue, To Do named", in(taskIn("ready", "active"), 10), Patch{Project: str("nq"), Status: str("to_do")}, "to_do", 10},
		{"into the queue of a workflow that has one", in(flatTask("to_do", "backlog"), 10), Patch{Project: str("infra")}, "ready", 10},
		{"the same with the sprint named on the way", flatTask("to_do", "backlog"), Patch{Project: str("infra"), Sprint: str("A")}, "ready", 10},
	} {
		cur := c.cur
		d, err := decide(context.Background(), newUpdTx(), &cur, c.p, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if d.next.Status != c.status || d.next.SprintID == nil || *d.next.SprintID != c.sprint {
			t.Errorf("%s: %s in sprint %v, want %s in %d", c.name, d.next.Status, OptID(d.next.SprintID), c.status, c.sprint)
		}
	}
}

func inClosed(s State) State {
	s.SprintID, s.SprintName, s.SprintState = i64(12), "Closed", "closed"
	return s
}

func TestUpdateStopsOnAccessDenied(t *testing.T) {
	denied := errors.New("denied")
	r := &denyRepo{err: denied}
	if _, err := Update(context.Background(), r, 1, Patch{}, nil); !errors.Is(err, denied) {
		t.Fatalf("%v", err)
	}
}

// A refusal before a step leaves no extra reads.
func TestDecideReadsInOrder(t *testing.T) {
	for _, c := range []struct {
		name  string
		cur   State
		p     Patch
		cfg   map[string]ChecklistCfg
		calls []string
	}{
		{"stale stops at once", taskIn("todo", "backlog"), Patch{IfUpdatedAt: "x", Project: str("kan")}, nil, []string{"last_author"}},
		{"unknown sprint before status", taskIn("todo", "backlog"), Patch{Sprint: str("zzz"), Status: str("nope")}, nil, []string{"sprint"}},
		{"project move reads target", taskIn("doing", "active"), Patch{Project: str("kan")}, nil, []string{"project", "workflow", "claim:key", "claim:seq", "checklists"}},
		{"move out of project reads default", taskIn("doing", "active"), Patch{Project: str("")}, nil, []string{"project", "workflow", "claim:key", "claim:seq", "checklists"}},
		{"labels claimed after reads", taskIn("todo", "backlog"), Patch{Tags: &[]string{"x"}}, nil, []string{"claim:labels"}},
		{"title only reads nothing", taskIn("todo", "backlog"), Patch{Title: str("новое")}, nil, nil},
		{"one config read per transition", freTask("open", "backlog"), Patch{Status: str("closed")},
			map[string]ChecklistCfg{FieldDoR: {Enabled: true, Mode: "warn"}, FieldDoD: {Enabled: true, Mode: "block"}}, []string{"checklists"}},
		{"no rule, no config read", taskIn("todo", "backlog"), Patch{Priority: str("P1")}, nil, nil},
	} {
		tx := newUpdTx()
		tx.cfg = c.cfg
		cur := c.cur
		decide(context.Background(), tx, &cur, c.p, nil)
		if !slices.Equal(tx.calls, c.calls) {
			t.Errorf("%s: обращения %v, ждали %v", c.name, tx.calls, c.calls)
		}
	}
}

func TestApplyChecks(t *testing.T) {
	tx := newUpdTx()
	tx.cfg = map[string]ChecklistCfg{FieldDoR: {Enabled: true, Mode: "warn"}}
	const at = "2026-12-01T10:00:00.000Z"
	custom, evs, err := ApplyChecks(context.Background(), tx, "infra", "", map[string]ChecklistOps{
		FieldDoR: {Add: []ChecklistNew{{Text: " Спека ", Required: true}, {Text: "Макет"}}},
	}, "dev", at)
	if err != nil || len(evs) != 2 {
		t.Fatalf("%v %v", evs, err)
	}
	items := mustItems(t, custom, FieldDoR)
	if len(items) != 2 || items[0].Text != "Спека" || !items[0].Required || items[0].ID == "" {
		t.Fatalf("пункты: %+v", items)
	}
	custom, evs, err = ApplyChecks(context.Background(), tx, "infra", custom, map[string]ChecklistOps{
		FieldDoR: {Check: []string{items[0].ID}, Move: []ChecklistMove{{ID: items[1].ID, To: 0}}},
	}, "dev", at)
	if err != nil || len(evs) != 2 {
		t.Fatalf("%v %v", evs, err)
	}
	if got := mustItems(t, custom, FieldDoR); got[0].ID != items[1].ID || !got[1].Done || got[1].By != "dev" || got[1].At != at {
		t.Fatalf("отметка и перенос: %+v", got)
	}
	custom, _, err = ApplyChecks(context.Background(), tx, "infra", custom, map[string]ChecklistOps{FieldDoR: {Remove: []string{items[0].ID, items[1].ID}}}, "dev", at)
	if err != nil || custom != "{}" {
		t.Fatalf("пустой список убирает поле: %q %v", custom, err)
	}

	for _, c := range []struct {
		name string
		ops  map[string]ChecklistOps
		key  string
	}{
		{"unknown field", map[string]ChecklistOps{"cf_nope": {}}, "err.checklist.unknown_field"},
		{"off", map[string]ChecklistOps{FieldDoD: {Add: []ChecklistNew{{Text: "x"}}}}, "err.checklist.off"},
		{"empty item", map[string]ChecklistOps{FieldDoR: {Add: []ChecklistNew{{Text: "  "}}}}, "err.checklist.empty_item"},
		{"no item", map[string]ChecklistOps{FieldDoR: {Check: []string{"zz"}}}, "err.checklist.no_item"},
		{"both", map[string]ChecklistOps{FieldDoR: {Check: []string{"a"}, Uncheck: []string{"a"}}}, "err.checklist.both"},
	} {
		if _, _, err := ApplyChecks(context.Background(), tx, "infra", "", c.ops, "dev", at); i18n.ErrKey(err) != c.key {
			t.Errorf("%s: ключ %q (%v), ждали %q", c.name, i18n.ErrKey(err), err, c.key)
		}
	}
}

func mustItems(t *testing.T, custom, field string) []ChecklistItemState {
	t.Helper()
	m, err := ParseCustom(custom)
	if err != nil {
		t.Fatal(err)
	}
	items, err := ItemsOf(m, field)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// The guard looks at the interface's methods, not at calls.
func TestReadsHasNoWrites(t *testing.T) {
	writes := []string{"Save", "Touch", "Insert", "Emit", "Replace", "Add", "Set", "Remove", "Delete", "Put", "Rebalance", "Savepoint"}
	bad := func(typ reflect.Type) (out []string) {
		for i := 0; i < typ.NumMethod(); i++ {
			name := typ.Method(i).Name
			for _, w := range writes {
				if strings.HasPrefix(name, w) {
					out = append(out, name)
				}
			}
		}
		return out
	}
	if got := bad(reflect.TypeOf((*Reads)(nil)).Elem()); len(got) != 0 {
		t.Errorf("в Reads записи: %v — решение пишет только через Claims", got)
	}
	if got := bad(reflect.TypeOf((*Tx)(nil)).Elem()); len(got) == 0 {
		t.Error("сторож не видит записей даже в Tx: список приставок устарел")
	}
}

// A simple project moves no card for its sprint, so a sprint card may arrive in any of its columns.
func TestDecideMoveInSprintToSimpleProject(t *testing.T) {
	tx := newUpdTx()
	own := kanbanWF()
	own.Project, own.Transitions = "kan", nil
	tx.wfs[2], tx.projects["kan"] = own, own
	cur := taskIn("ready", "active")
	cur.SprintID, cur.SprintName, cur.SprintState = i64(10), "A", "active"
	d, err := decide(context.Background(), tx, &cur, Patch{Project: str("kan"), Status: str("new")}, nil)
	if err != nil || d.next.Status != "new" {
		t.Fatalf("%+v %v", d, err)
	}
}

// A project's lists are asked when an issue comes to it and when it leaves with another category.
func TestDecideProjectMoveAsksRules(t *testing.T) {
	block, warn := ChecklistCfg{Enabled: true, Mode: "block"}, ChecklistCfg{Enabled: true, Mode: "warn"}
	infra := func(field string, c ChecklistCfg) map[string]map[string]ChecklistCfg {
		return map[string]map[string]ChecklistCfg{"infra": {field: c}}
	}
	fre := func(field string, c ChecklistCfg) map[string]map[string]ChecklistCfg {
		return map[string]map[string]ChecklistCfg{"fre": {field: c}}
	}
	fromOld := taskIn("doing", "active") // the same workflow as in infra
	fromOld.Project, fromOld.SprintID, fromOld.SprintName, fromOld.SprintState = "old", i64(10), "A", "active"
	for _, c := range []struct {
		name  string
		cur   State
		p     Patch
		cfg   map[string]map[string]ChecklistCfg
		rules []string // nil: passes
	}{
		{"done comes in", freTask("closed", "done"), Patch{Project: str("infra")}, infra(FieldDoD, block), []string{RuleCloseDoD}},
		{"started comes in", freTask("wip", "active"), Patch{Project: str("infra")}, infra(FieldDoR, block), []string{RuleStartDoR}},
		{"warned", freTask("closed", "done"), Patch{Project: str("infra")}, infra(FieldDoD, warn), []string{RuleCloseDoD}},
		{"acknowledged", freTask("closed", "done"), Patch{Project: str("infra"), AckWarnings: true}, infra(FieldDoD, warn), nil},
		{"backlog comes in", freTask("open", "backlog"), Patch{Project: str("infra")}, infra(FieldDoR, block), nil},
		{"started, closing comes later", freTask("wip", "active"), Patch{Project: str("infra")}, infra(FieldDoD, block), nil},
		{"leaves closed", taskIn("doing", "active"), Patch{Project: str("fre"), Status: str("closed")}, infra(FieldDoD, block), []string{RuleCloseDoD}},
		{"leaves started", func() State { s := taskIn("todo", "backlog"); return s }(), Patch{Project: str("fre"), Status: str("wip")}, infra(FieldDoR, block), []string{RuleStartDoR}},
		{"leaves as it is", taskIn("doing", "active"), Patch{Project: str("fre")}, infra(FieldDoR, block), nil},
		{"started goes to the backlog", freTask("wip", "active"), Patch{Project: str("infra"), Status: str("todo")}, infra(FieldDoR, block), nil},
		{"closed is opened again", freTask("closed", "done"), Patch{Project: str("infra"), Status: str("ready")}, infra(FieldDoD, block), nil},
		{"closed is opened and started", freTask("closed", "done"), Patch{Project: str("infra"), Status: str("ready")}, infra(FieldDoR, block), []string{RuleStartDoR}},
		{"starts on the way in", freTask("open", "backlog"), Patch{Project: str("infra"), Status: str("ready")}, infra(FieldDoR, block), []string{RuleStartDoR}},
		{"out of the sprint through the queue", fromOld, Patch{Project: str("infra"), Sprint: str("")}, infra(FieldDoR, block), nil},
		{"closes on the way in", taskIn("doing", "active"), Patch{Project: str("fre"), Status: str("closed")}, fre(FieldDoD, block), []string{RuleCloseDoD}},
	} {
		tx := newUpdTx()
		tx.cfgOf = c.cfg
		unmet := []ChecklistItemState{{ID: "a", Text: "Spec", Required: true}}
		tx.items = map[string][]ChecklistItemState{FieldDoR: unmet, FieldDoD: unmet}
		_, err := decide(context.Background(), tx, &c.cur, c.p, nil)
		if (err == nil) != (c.rules == nil) || !slices.Equal(RulesOf(err), c.rules) {
			t.Errorf("%s: %v %v, want %v", c.name, err, RulesOf(err), c.rules)
		}
	}
}

func TestDecideLeavesSprintByTheUsualWay(t *testing.T) {
	in := func(status, category, state string) State {
		s := taskIn(status, category)
		s.SprintID, s.SprintName, s.SprintState = i64(10), "A", state
		return s
	}
	for _, c := range []struct {
		name string
		cur  State
		p    Patch
		want string
	}{
		{"through the queue", in("doing", "active", "active"), Patch{Sprint: str("")}, "todo"},
		{"the same with the backlog named", in("doing", "active", "active"), Patch{Sprint: str(""), Status: str("todo")}, "todo"},
		{"backlog named, direct way", in("ready", "active", "active"), Patch{Sprint: str(""), Status: str("todo")}, "todo"},
		{"to another sprint as it is", in("doing", "active", "active"), Patch{Sprint: str("B")}, "doing"},
		{"opened again in a closed sprint", in("done", "done", "closed"), Patch{Sprint: str(""), Status: str("ready")}, "ready"},
		{"done leaves a planned sprint", in("done", "done", "planned"), Patch{Sprint: str("")}, "done"},
	} {
		d, err := decide(context.Background(), newUpdTx(), &c.cur, c.p, nil)
		if err != nil || d.next.Status != c.want {
			t.Errorf("%s: %+v %v, want %s", c.name, d, err, c.want)
		}
	}
}

func TestRefusalsNameTheRule(t *testing.T) {
	in := taskIn("doing", "active")
	in.SprintID, in.SprintName, in.SprintState = i64(10), "A", "active"
	done := in
	done.Status, done.StatusLabel, done.Category = "done", "Done", "done"
	for _, c := range []struct {
		cur  State
		p    Patch
		rule string
	}{
		{in, Patch{Status: str("todo")}, RuleMoveGraph},
		{taskIn("ready", "active"), Patch{Status: str("todo"), Sprint: str("A")}, RuleSprintNoBacklog},
		{done, Patch{Sprint: str("")}, RuleSprintFinished},
		{in, Patch{Sprint: str(""), Status: str("ready")}, RuleSprintLeave},
		{in, Patch{Sprint: str("next")}, RuleSprintPostpone},
	} {
		if _, err := decide(context.Background(), newUpdTx(), &c.cur, c.p, nil); !slices.Equal(RulesOf(err), []string{c.rule}) {
			t.Errorf("%+v: %v %v, want %s", c.p, err, RulesOf(err), c.rule)
		}
	}
}
