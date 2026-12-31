package issue

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

type State struct {
	ID                                     int64
	Key, Type, Title, Description          string
	Status, StatusLabel, Category, Project string
	Priority                               int
	Assignee, Refs, Due, Start             string
	Points                                 *int
	Hours                                  *float64
	Value                                  *int
	Seq                                    *int64
	FixVersionID                           *int64
	FixVersion                             string
	SprintID                               *int64
	SprintName, SprintState                string
	NextSprint                             bool // SprintID тогда нет
	ExplicitMin                            *int
	WorkflowID                             int64
	ProjectArchived                        bool
	Custom, DoneAt, UpdatedAt, Rank        string
	Tags                                   []string // только то, что заполнил RunBatch
}

func (s *State) Handle() string {
	if s.Key != "" {
		return s.Key
	}
	return "#" + strconv.FormatInt(s.ID, 10)
}

func (s *State) Placed() Placed {
	return Placed{Status: s.Status, StatusLabel: s.StatusLabel, Category: s.Category, SprintState: s.SprintState, Handle: s.Handle()}
}

// before зовётся в той же транзакции до правки: адаптер снимает там задачу «до».
func Update(ctx context.Context, r Repo, id int64, p Patch, before func(Tx) error) (warned []string, err error) {
	ctx = Guarded(ctx)
	if err := r.CheckUpdate(ctx, id, p); err != nil {
		return nil, err
	}
	if p.Status != nil || p.Sprint != nil || p.Project != nil {
		ctx = prefetchRuleGit(ctx, r, id)
	}
	err = r.Write(ctx, func(tx Tx) error {
		if before != nil {
			if err := before(tx); err != nil {
				return err
			}
		}
		return Apply(ctx, tx, id, p, &warned)
	})
	if err != nil {
		return nil, err
	}
	return warned, nil
}

func Apply(ctx context.Context, tx Tx, id int64, p Patch, warned *[]string) error {
	return apply(ctx, tx, id, p, warned, false)
}

// fromDraft: the sprint of p is the draft the issue waited in, now planned. The move is decided as from "next", and the
// row is written only if the status changes with it.
func apply(ctx context.Context, tx Tx, id int64, p Patch, warned *[]string, fromDraft bool) error {
	cur, err := tx.Current(ctx, id)
	if err != nil {
		return err
	}
	if fromDraft {
		cur.SprintID, cur.SprintName, cur.SprintState, cur.NextSprint = nil, "", "", true
	}
	d, err := decide(ctx, tx, cur, p, warned)
	if err != nil || d.noop {
		return err
	}
	d.unsaved = fromDraft && d.next.Status == cur.Status && d.next.Category == cur.Category
	return d.write(ctx, tx, id)
}

type effect struct {
	blockers *bool // true — закрыта
}

type decision struct {
	noop        bool
	author      string
	cur, next   *State
	events      []i18n.M
	descEvent   int
	typeChanged bool
	tags        []string
	tagsChanged bool
	parent      parentChange
	comment     string
	relink      bool
	effects     []effect
	unsaved     bool // the events are all there is to write
}

type parentChange struct {
	changed        bool
	curParent, new int64
}

// Порядок шагов определяет, какой из двух отказов увидит клиент.
type upd struct {
	tx     Reads
	p      Patch
	warned *[]string
	d      *decision
	reason Paren

	curWF, nextWF *workflow.Workflow
	sprintEvent   int    // статус по правилу «спринт ⇔ статус» пишется в него же
	sprintBare    i18n.M // без пояснения: у составной записи оно в конце
	via           string // очередь, пройденная по дороге в бэклог
}

func decide(ctx context.Context, tx Reads, cur *State, p Patch, warned *[]string) (*decision, error) {
	author := tx.Author(p.Author)
	if p.IfUpdatedAt != "" && p.IfUpdatedAt != cur.UpdatedAt {
		return nil, i18n.Conflict("err.conflict.stale", cur.ID, OptStr(tx.LastAuthor(ctx, cur.ID)), cur.UpdatedAt)
	}
	next := *cur
	u := &upd{tx: tx, p: p, warned: warned, sprintEvent: -1,
		d: &decision{author: author, cur: cur, next: &next, descEvent: -1}}
	if r := strings.TrimSpace(p.Reason); r != "" {
		u.reason = Paren{r}
	}
	for _, step := range []func(context.Context) error{u.fields, u.place, u.status, u.closedSprint, u.parent, u.projectType, u.checks} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	return u.d, u.finish()
}

func (u *upd) change(field Fld, from, to any) {
	u.d.events = append(u.d.events, Ev("ev.chg", field, from, to, u.reason))
}

func (u *upd) fields(ctx context.Context) error {
	p, d := u.p, u.d
	cur, next := d.cur, d.next
	if p.Title != nil {
		v := strings.TrimSpace(*p.Title)
		if err := CheckTitle(v); err != nil {
			return err
		}
		if v != cur.Title {
			u.change("Summary", cur.Title, v)
			next.Title = v
		}
	}
	if p.Type != nil {
		types, err := u.tx.Types(ctx)
		if err != nil {
			return err
		}
		v, err := types.Norm(*p.Type)
		if err != nil {
			return err
		}
		if v != "" && v != cur.Type {
			u.change("Type", Typ(cur.Type), Typ(v))
			next.Type = v
			d.typeChanged = true
		}
	}
	if p.Description != nil && *p.Description != cur.Description {
		if err := CheckText(i18n.Key("err.w.description"), *p.Description); err != nil {
			return err
		}
		d.descEvent = len(d.events)
		d.events = append(d.events, TextChange("Description", cur.Description, u.reason))
		next.Description = *p.Description
	}
	if p.Priority != nil {
		v, err := ParsePriority(*p.Priority)
		if err != nil {
			return err
		}
		if v != cur.Priority {
			u.change("Priority", PriorityLabel(cur.Priority), PriorityLabel(v))
			next.Priority = v
		}
	}
	if p.Assignee != nil {
		v := AssigneeValue(ctx, *p.Assignee)
		if err := u.mayAssign(ctx, v); err != nil {
			return err
		}
		if v != cur.Assignee {
			u.change("Assignee", OptStr(cur.Assignee), OptStr(v))
			next.Assignee = v
		} else if err := u.relink(ctx, v); err != nil {
			return err
		}
	}
	if p.Refs != nil && *p.Refs != cur.Refs {
		if err := CheckText(i18n.Key("err.w.refs"), *p.Refs); err != nil {
			return err
		}
		d.events = append(d.events, TextChange("References", cur.Refs, u.reason))
		next.Refs = *p.Refs
	}
	if p.Due != nil && strings.TrimSpace(*p.Due) != cur.Due {
		v := strings.TrimSpace(*p.Due)
		if err := CheckDue(v); err != nil {
			return err
		}
		u.change("Due date", OptStr(cur.Due), OptStr(v))
		next.Due = v
	}
	if p.Start != nil && strings.TrimSpace(*p.Start) != cur.Start {
		v := strings.TrimSpace(*p.Start)
		if err := CheckDate(i18n.Key("err.w.start"), v); err != nil {
			return err
		}
		u.change("Start date", OptStr(cur.Start), OptStr(v))
		next.Start = v
	}
	if p.Start != nil || p.Due != nil {
		if err := CheckSpan(next.Start, next.Due); err != nil {
			return err
		}
	}
	if p.Points != nil {
		var v *int
		if *p.Points != 0 {
			if err := CheckPoints(*p.Points); err != nil {
				return err
			}
			v = p.Points
		}
		if OptInt(v) != OptInt(cur.Points) {
			u.change("Estimation", OptInt(cur.Points), OptInt(v))
			next.Points = v
		}
	}
	if p.Hours != nil {
		var v *float64
		if math.IsNaN(*p.Hours) {
			return i18n.Invalid("err.task.hours_nan")
		}
		if *p.Hours > 0 {
			if err := CheckHours(i18n.Key("err.w.estimate"), *p.Hours); err != nil {
				return err
			}
			v = p.Hours
		}
		f := func(h *float64) string {
			if h == nil {
				return "—"
			}
			return strconv.FormatFloat(*h, 'f', -1, 64)
		}
		if f(v) != f(cur.Hours) {
			u.change("Original estimate", f(cur.Hours), f(v))
			next.Hours = v
		}
	}
	if p.Remaining != nil {
		var v *int
		if *p.Remaining != -1 { // -1 — снять явный остаток
			if err := CheckHours(i18n.Key("err.w.remaining"), *p.Remaining); err != nil {
				return err
			}
			m := HoursToMin(*p.Remaining)
			v = &m
		}
		f := func(m *int) string {
			if m == nil {
				return "—"
			}
			return strconv.FormatFloat(MinToHours(*m), 'f', -1, 64)
		}
		if OptInt(v) != OptInt(cur.ExplicitMin) {
			u.change("Remaining", f(cur.ExplicitMin), f(v))
			next.ExplicitMin = v
		}
	}
	if p.Value != nil {
		var v *int
		if *p.Value != 0 {
			if err := CheckValue(*p.Value); err != nil {
				return err
			}
			v = p.Value
		}
		if OptInt(v) != OptInt(cur.Value) {
			u.change("Value", OptInt(cur.Value), OptInt(v))
			next.Value = v
		}
	}
	if p.Tags != nil {
		newTags := NormTags(*p.Tags)
		old, err := u.tx.Tags(ctx, cur.ID)
		if err != nil {
			return err
		}
		if strings.Join(old, ",") != strings.Join(newTags, ",") {
			if err := u.tx.EnsureLabels(ctx, newTags, p.CreateLabels, d.author); err != nil {
				return err
			}
			d.tags, d.tagsChanged = newTags, true
			u.change("Labels", OptStr(strings.Join(old, ", ")), OptStr(strings.Join(newTags, ", ")))
		}
	}
	return nil
}

// a type outside the set is refused only when the type or the project changes: the issues it already has stay editable
func (u *upd) projectType(ctx context.Context) error {
	cur, next := u.d.cur, u.d.next
	if next.Type == cur.Type && next.Project == cur.Project {
		return nil
	}
	types, err := u.tx.Types(ctx)
	if err != nil {
		return err
	}
	set, err := u.tx.ProjectTypes(ctx, next.Project)
	if err != nil {
		return err
	}
	return CheckProjectType(types, set, next.Project, next.Type)
}

// Without assign, take covers only a free issue for oneself and dropping one's own. Called inside the write
// transaction, so of two takes at once one wins.
func (u *upd) mayAssign(ctx context.Context, to string) error {
	w, cur := WriterOf(ctx), u.d.cur
	if w == nil || w.Can(PermAssign, cur.Project) {
		return nil
	}
	if !w.Can(PermTake, cur.Project) {
		linked, err := u.tx.AssigneeID(ctx, cur.ID)
		if err != nil {
			return err
		}
		author, err := u.tx.AuthorID(ctx, cur.ID)
		if err != nil {
			return err
		}
		if !w.CanOn(PermTake, cur.Project, linked, author) {
			return ForbiddenTaskPerm(PermTake, cur.ID, cur.Project)
		}
	}
	switch {
	case to == cur.Assignee:
		return nil
	case cur.Assignee == "" && to == w.Author:
		return nil
	case to == "" && w.UserID != 0:
		linked, err := u.tx.AssigneeID(ctx, cur.ID)
		if err != nil {
			return err
		}
		if linked == w.UserID {
			return nil
		}
	}
	return ForbiddenTaskPerm(PermAssign, cur.ID, cur.Project)
}

// Naming the current assignee again links a name that was there before its user. Never under take: a new user
// with an old name would claim the issues.
func (u *upd) relink(ctx context.Context, name string) error {
	if w := WriterOf(ctx); name == "" || w != nil && !w.Can(PermAssign, u.d.cur.Project) {
		return nil
	}
	ok, err := u.tx.Linkable(ctx, u.d.cur.ID)
	if ok {
		u.d.relink = true
		u.d.events = append(u.d.events, Ev("ev.assignee_linked", name))
	}
	return err
}

// Проект и статус решаются вместе: перенос в проект с другим процессом — это и смена статуса.
func (u *upd) place(ctx context.Context) error {
	p, d, tx := u.p, u.d, u.tx
	cur, next := d.cur, d.next
	var err error
	if u.curWF, err = LoadWorkflow(ctx, tx, cur.WorkflowID); err != nil {
		return err
	}
	u.nextWF = u.curWF

	if p.Project != nil && strings.TrimSpace(*p.Project) != cur.Project {
		v := strings.TrimSpace(*p.Project)
		if err := tx.ProjectWritable(ctx, v); err != nil {
			return err
		}
		if u.nextWF, err = WorkflowOf(ctx, tx, v); err != nil {
			return err
		}
		u.change("Project", OptStr(cur.Project), OptStr(v))
		next.Project = v
		// Прежний ключ остаётся искомым.
		if err := tx.RememberKey(ctx, cur.Key, cur.ID); err != nil {
			return err
		}
		if next.Seq, err = tx.NextSeq(ctx, v); err != nil {
			return err
		}
		if next.Key, err = tx.KeyOf(ctx, v, next.Seq); err != nil {
			return err
		}
		if next.Key != cur.Key {
			u.change("Key", OptStr(cur.Key), OptStr(next.Key))
		}
	}
	// Перенос в другой проект снимает версию, если не указана версия нового.
	if p.FixVersion != nil || next.Project != cur.Project {
		var want *int64
		if p.FixVersion != nil {
			if want, err = tx.ResolveVersion(ctx, next.Project, *p.FixVersion); err != nil {
				return err
			}
		}
		if OptID(want) != OptID(cur.FixVersionID) {
			if err := tx.OpenVersion(ctx, want); err != nil {
				return err
			}
			name := "—"
			if want != nil {
				name = tx.VersionName(ctx, *want)
			}
			u.change("Fix version", OptStr(cur.FixVersion), name)
			next.FixVersionID, next.FixVersion = want, ""
			if want != nil {
				next.FixVersion = name
			}
		}
	}
	if u.backToBacklog() {
		if err := u.may(ctx, PermPlan); err != nil {
			return err
		}
		none := ""
		p.Sprint, u.p.Sprint = &none, &none
	}
	// Спринт общий для всех проектов: перенос задачи спринта не меняет.
	if p.Sprint != nil {
		want, marked, err := tx.ResolveSprint(ctx, *p.Sprint)
		if err != nil {
			return err
		}
		if marked && workflow.IsClosed(cur.Category) {
			return i18n.Invalid("err.sprint.next_closed", cur.Handle())
		}
		if OptID(want) != OptID(cur.SprintID) || marked != cur.NextSprint {
			var name, from any = i18n.Key("ev.v.backlog"), i18n.Key("ev.v.backlog")
			if marked {
				name = i18n.Key("ev.v.next_sprint")
			}
			if want != nil {
				name = tx.SprintName(ctx, *want)
			}
			if cur.NextSprint {
				from = i18n.Key("ev.v.next_sprint")
			}
			if cur.SprintName != "" {
				from = cur.SprintName
			}
			u.change("Sprint", from, name)
			u.sprintEvent = len(d.events) - 1
			u.sprintBare = Ev("ev.chg", Fld("Sprint"), from, name, Paren(nil))
			next.SprintID, next.NextSprint, next.SprintName = want, marked, ""
			if want != nil {
				next.SprintName, _ = name.(string)
			}
		}
	}
	return nil
}

// backToBacklog: finished work opened again into the backlog leaves its sprint in the same movement. It has no other way
// there: while it is done, it stays in the sprint. A closed sprint it leaves by itself.
func (u *upd) backToBacklog() bool {
	cur, p := u.d.cur, u.p
	if p.Sprint != nil || p.Status == nil || cur.SprintID == nil || cur.SprintState == "closed" || !workflow.IsClosed(cur.Category) {
		return false
	}
	to := u.nextWF.Status(*p.Status)
	return to != nil && u.nextWF.OutOfSprint(to) && (u.nextWF.ID != u.curWF.ID || u.nextWF.CanMove(cur.Status, to.Key))
}

// Явный, по правилу «спринт ⇔ статус» или по переезду в другой процесс.
func (u *upd) status(ctx context.Context) error {
	p, d, tx := u.p, u.d, u.tx
	cur, next := d.cur, d.next
	curWF, nextWF := u.curWF, u.nextWF

	curSt := curWF.Status(cur.Status)
	if curSt == nil { // так быть не должно, но не падаем
		curSt = &workflow.WStatus{Key: cur.Status, Label: cur.Status, Category: cur.Category}
	}
	target := cur.Status
	if p.Status != nil && *p.Status != "" {
		target = *p.Status
	}
	var why Paren
	bySprint := false
	// Перенос в другой проект правило не запускает; тот же статус не отключает замки.
	statusGiven := p.Status != nil && *p.Status != "" && *p.Status != cur.Status
	// начатую задачу по тому же правилу не пускает
	marking := next.NextSprint && !cur.NextSprint
	leaving := p.Sprint != nil && next.SprintID == nil && cur.SprintID != nil && !marking
	// naming the backlog it goes to anyway does not close the way there
	if statusGiven && leaving && nextWF.ID == curWF.ID && !nextWF.CanMove(cur.Status, target) {
		if to, err := SprintMoveStatus(nextWF, cur.Placed(), nil); err == nil && to == target {
			statusGiven = false
		}
	}
	// Шаг sprint применяется первым (Backlog → To Do), переход state проверяется от него, если оттуда он есть.
	from, stepTo := cur.Status, ""
	if !statusGiven && p.Sprint != nil && nextWF.ID == curWF.ID && (OptID(next.SprintID) != OptID(cur.SprintID) || marking) {
		to, err := SprintMoveStatus(nextWF, cur.Placed(), next.SprintID)
		via := ""
		if err == nil && to != "" && next.SprintID == nil && !nextWF.CanMove(cur.Status, to) {
			via, _ = nextWF.SprintLeaveVia(cur.Status)
		}
		// отметка «следующий» — не бэклог: начатую туда не сбрасываем
		if via != "" && marking {
			err = ruled(RuleSprintPostpone, i18n.Invalid("err.sprint.move_first", cur.Handle(), cur.StatusLabel, nextWF.Status(via).Label))
		}
		if marking {
			err = postponed(err)
		}
		if err != nil {
			return err
		}
		if to != "" {
			target, bySprint = to, true
			if via != "" {
				// проход через очередь — смена статуса, одного права на план для неё мало
				if err := u.may(ctx, PermTransition); err != nil {
					return err
				}
				from, stepTo, u.via = via, via, via
			}
		}
	}
	if statusGiven && p.Sprint != nil && next.SprintID != nil && OptID(next.SprintID) != OptID(cur.SprintID) && nextWF.ID == curWF.ID {
		if to, err := SprintMoveStatus(nextWF, cur.Placed(), next.SprintID); err == nil && to != "" && to != cur.Status && nextWF.Status(to) != nil && nextWF.CanMove(to, target) {
			from, stepTo = to, to
		}
	}
	if nextWF.ID == curWF.ID {
		if nextWF.Status(target) == nil {
			return nextWF.UnknownStatusErr(target)
		}
		// Незавершённую нельзя «закрыть и выйти» из идущего спринта, а Backlog-задача не живёт в спринте.
		if statusGiven && p.Sprint != nil && OptID(next.SprintID) != OptID(cur.SprintID) {
			tc := nextWF.Status(target).Category
			if cur.SprintState == "active" && workflow.IsClosed(tc) {
				return ruled(RuleSprintFinished, i18n.Invalid("err.task.in_active_sprint", cur.Handle(), cur.SprintName))
			}
			if next.SprintID != nil && tc == "backlog" && !nextWF.SprintQueue(nextWF.Status(target)) && !workflow.IsClosed(cur.Category) {
				lb := nextWF.Status(target).Label
				return ruled(RuleSprintNoBacklog, i18n.Invalid("err.task.sprint_status", cur.Handle(), lb, lb))
			}
		}
		if !nextWF.CanMove(from, target) {
			return ruled(RuleMoveGraph, nextWF.TransitionErr(from, target))
		}
	} else {
		// Явный статус — тот, куда отвёл бы переезд, или один разрешённый шаг от него. Шаг со сменой категории должен разрешать и старый процесс: иначе «уйти в свободный процесс и вернуться» обходило бы строгий.
		mapped := nextWF.MapTo(*curSt)
		// what waited for its start inside a sprint goes on waiting: in the queue, where the new process has one
		if next.SprintID != nil && curWF.SprintQueue(curSt) && nextWF.OutOfSprint(nextWF.Status(mapped)) {
			mapped = nextWF.SprintEnterStatus(mapped)
		}
		if p.Status == nil || *p.Status == "" {
			target = mapped
		}
		ts := nextWF.Status(target)
		if ts == nil {
			return nextWF.UnknownStatusErr(target)
		}
		// Backlog-задача не живёт в спринте, и после переезда тоже.
		if next.SprintID != nil && nextWF.OutOfSprint(ts) && !workflow.IsClosed(cur.Category) {
			return ruled(RuleSprintNoBacklog, i18n.Invalid("err.task.sprint_status_new", cur.Handle(), ts.Label, ts.Label))
		}
		if target != mapped && !nextWF.CanMove(mapped, target) {
			return ruled(RuleMoveGraph, i18n.Invalid("err.task.move_project_wf",
				nextWF.Name, nextWF.Status(mapped).Label, ts.Label, workflow.StatusNames(append([]workflow.WStatus{*nextWF.Status(mapped)}, nextWF.AllowedFrom(mapped)...))))
		}
		if ts.Category != curSt.Category && !curWF.Free() && !curWF.ReachesCategory(cur.Status, ts.Category) {
			return ruled(RuleMoveGraph, i18n.Invalid("err.task.move_out_wf",
				curWF.Name, curSt.Label, workflow.CategoryLabel(ts.Category), workflow.StatusNames(curWF.AllowedFrom(cur.Status))))
		}
		why = Paren{Ev("ev.why_move_wf", nextWF.Name)}
	}
	nextSt := nextWF.Status(target)
	if err := u.sprintAgrees(nextSt, marking, leaving); err != nil {
		return err
	}
	if next.NextSprint && workflow.IsClosed(nextSt.Category) {
		if marking {
			return i18n.Invalid("err.sprint.next_closed", cur.Handle())
		}
		next.NextSprint = false
		u.change("Sprint", i18n.Key("ev.v.next_sprint"), i18n.Key("ev.v.backlog"))
	}
	// И смена категории при том же ключе (в новом процессе у ключа другой смысл).
	if target == cur.Status && nextSt.Category == cur.Category {
		return nil
	}
	next.Status = target
	next.Category = nextSt.Category
	notes := append(append(Paren{}, why...), u.reason...)
	status := func(from, to St, n Paren) i18n.M { return Ev("ev.chg", Fld("State"), from, to, n) }
	var parts []i18n.M
	prev := StOf(curWF, curSt)
	if stepTo != "" {
		step := StOf(nextWF, nextWF.Status(stepTo))
		if target == stepTo {
			parts = append(parts, status(prev, step, notes))
		} else {
			parts = append(parts, status(prev, step, nil))
		}
		prev = step
	}
	if stepTo == "" || target != stepTo {
		parts = append(parts, status(prev, StOf(nextWF, nextSt), notes))
	}
	if (bySprint || stepTo != "") && u.sprintEvent >= 0 {
		// Одна запись и одно уведомление.
		d.events[u.sprintEvent] = Join(append([]i18n.M{u.sprintBare}, parts...)...)
	} else {
		d.events = append(d.events, parts...)
	}
	switch {
	case workflow.IsClosed(nextSt.Category) && !workflow.IsClosed(cur.Category):
		next.DoneAt = tx.Stamp()
	case !workflow.IsClosed(nextSt.Category):
		next.DoneAt = ""
	}
	if workflow.IsClosed(nextSt.Category) != workflow.IsClosed(cur.Category) {
		closed := workflow.IsClosed(nextSt.Category)
		d.effects = append(d.effects, effect{blockers: &closed})
	}
	return nil
}

// sprintAgrees holds the sprint and the status of the issue together, however they were named. The sprint of a simple
// project moves no card, so there only finished work is held.
func (u *upd) sprintAgrees(to *workflow.WStatus, marking, leaving bool) error {
	cur, next := u.d.cur, u.d.next
	closed := workflow.IsClosed(cur.Category)
	changed := marking || u.p.Sprint != nil && OptID(next.SprintID) != OptID(cur.SprintID)
	if workflow.IsClosed(to.Category) {
		switch {
		case !changed || cur.SprintState != "active":
			return nil
		case closed:
			return ruled(RuleSprintFinished, i18n.Invalid("err.sprint.finished_stays", cur.Handle(), cur.StatusLabel))
		}
		return ruled(RuleSprintFinished, i18n.Invalid("err.task.in_active_sprint", cur.Handle(), cur.SprintName))
	}
	// what is opened again leaves a closed sprint by itself, in any status
	freed := closed && cur.SprintState == "closed" && OptID(next.SprintID) == OptID(cur.SprintID)
	if to.Category == "backlog" {
		if next.SprintID != nil && !freed && cur.Category != "backlog" && u.nextWF.OutOfSprint(to) {
			if changed {
				return ruled(RuleSprintNoBacklog, i18n.Invalid("err.task.sprint_status", cur.Handle(), to.Label, to.Label))
			}
			return ruled(RuleSprintNoBacklog, i18n.Invalid("err.sprint.backlog_inside", cur.Handle(), next.SprintName, to.Label))
		}
		return nil
	}
	switch {
	case marking && u.nextWF.Project == "":
		return ruled(RuleSprintPostpone, i18n.Invalid("err.sprint.next_started", cur.Handle(), to.Label))
	case leaving && cur.Category != "backlog" && !(closed && cur.SprintState == "closed") && u.curWF.Project == "":
		if u.p.Status == nil || *u.p.Status == "" { // the move to another project set the status
			return ruled(RuleSprintLeave, i18n.Invalid("err.sprint.leave_first", cur.Handle(), to.Label))
		}
		return ruled(RuleSprintLeave, i18n.Invalid("err.sprint.leave_started", cur.Handle(), to.Label))
	}
	return nil
}

func (u *upd) may(ctx context.Context, perm string) error {
	w, cur := WriterOf(ctx), u.d.cur
	if w == nil || w.Can(perm, cur.Project) {
		return nil
	}
	assignee, err := u.tx.AssigneeID(ctx, cur.ID)
	if err != nil {
		return err
	}
	author, err := u.tx.AuthorID(ctx, cur.ID)
	if err != nil {
		return err
	}
	if !w.CanOn(perm, cur.Project, assignee, author) {
		return ForbiddenTaskPerm(perm, cur.ID, cur.Project)
	}
	return nil
}

// Пока задача в закрытом спринте сделана или отменена, её не переносят и SP не меняют. Переоткрытая вынимается; отчёт закрытого читает замороженный sprint_tasks.
func (u *upd) closedSprint(ctx context.Context) error {
	d := u.d
	cur, next := d.cur, d.next
	if cur.SprintState != "closed" || !workflow.IsClosed(cur.Category) {
		return nil
	}
	reopened := !workflow.IsClosed(next.Category)
	switch {
	case reopened:
		if OptID(next.SprintID) == OptID(cur.SprintID) {
			next.SprintID, next.SprintName = nil, ""
			d.events = append(d.events, Ev("ev.sprint_detached", cur.SprintName))
		}
	case next.Project != cur.Project:
		return i18n.Invalid("err.task.closed_sprint_move", cur.Handle(), cur.SprintName)
	case OptID(next.SprintID) != OptID(cur.SprintID):
		return i18n.Invalid("err.task.completed_sprint_move", cur.Handle(), cur.SprintName)
	case OptInt(next.Points) != OptInt(cur.Points):
		return i18n.Invalid("err.task.closed_sprint_estimate", cur.Handle(), cur.SprintName)
	}
	return nil
}

func (u *upd) parent(ctx context.Context) error {
	if u.p.Parent == nil {
		return nil
	}
	var curParent, newParent int64
	var err error
	if *u.p.Parent != "" {
		if newParent, err = u.tx.ResolveRef(ctx, *u.p.Parent); err != nil {
			return err
		}
	}
	if curParent, err = u.tx.ParentOf(ctx, u.d.cur.ID); err != nil {
		return err
	}
	u.d.parent = parentChange{changed: newParent != curParent, curParent: curParent, new: newParent}
	return nil
}

func (u *upd) checks(ctx context.Context) error {
	d := u.d
	cur, next := d.cur, d.next
	if len(u.p.Fields) > 0 {
		custom, evs, err := ApplyChecks(ctx, u.tx, next.Project, cur.Custom, u.p.Fields, d.author, u.tx.Stamp())
		if err != nil {
			return err
		}
		if len(evs) > 0 {
			next.Custom = custom
			d.events = append(d.events, evs...)
		}
	}
	moved := next.Project != cur.Project
	if len(u.p.Values) > 0 || moved && next.Custom != "" && next.Custom != "{}" {
		custom, evs, err := ApplyValues(ctx, u.tx, ValueEdit{Project: next.Project, Type: next.Type, Moved: moved, Custom: next.Custom, Values: u.p.Values, Reason: u.reason})
		if err != nil {
			return err
		}
		if len(evs) > 0 {
			next.Custom = custom
			d.events = append(d.events, evs...)
		}
	}
	if err := u.required(ctx); err != nil {
		return err
	}
	steps := u.steps()
	// the standard process has no rule about the other events here
	if u.tx.Extensions() != nil {
		steps = u.withPlacing(steps)
	}
	if len(steps) == 0 {
		return nil
	}
	var parent *int64
	if d.parent.changed {
		parent = &d.parent.new
	}
	tags, _ := ctx.Value(knownTagsKey{}).([]string)
	if d.tagsChanged {
		tags = append([]string{}, d.tags...) // none left is not "read them"
	}
	evs, err := askRules(ctx, u.tx, stepsAsk{handle: cur.Handle(), who: d.author, task: cur.ID, custom: next.Custom, tags: tags,
		parent: parent, comment: strings.TrimSpace(u.p.Comment), ack: u.p.AckWarnings, warned: u.warned}, steps)
	d.events = append(d.events, evs...)
	return err
}

// steps are the changes of status the rules are asked about.
func (u *upd) steps() []ruleStep {
	cur, next := u.d.cur, u.d.next
	from, to := u.curWF.Status(cur.Status), u.nextWF.Status(next.Status)
	step := func(from, to *workflow.WStatus, fromCat string) ruleStep {
		at := *next
		at.Status, at.Category = to.Key, to.Category
		return ruleStep{event: luaapi.EventStatus, state: &at, from: from, to: to, fromCat: fromCat, simple: u.nextWF.Project != ""}
	}
	if next.Project == cur.Project {
		switch {
		case next.Category == cur.Category && next.Status == cur.Status:
			return nil
		case u.via != "":
			// проход через очередь проверяется как два перехода
			mid := u.nextWF.Status(u.via)
			return []ruleStep{step(from, mid, cur.Category), step(mid, to, mid.Category)}
		}
		return []ruleStep{step(from, to, cur.Category)}
	}
	// Two projects: the one it leaves is asked about a change of category, the one it comes to as about a new issue
	// that starts right where this one ends. So its rules hold whatever was done to the issue in another project.
	var out []ruleStep
	if next.Category != cur.Category {
		left := step(from, to, cur.Category)
		left.state.Project, left.state.Key, left.state.FixVersion = cur.Project, cur.Key, cur.FixVersion
		left.simple = u.curWF.Project != ""
		out = append(out, left)
	}
	switch {
	case to.Category != "backlog":
		out = append(out, step(nil, to, "backlog"))
	case cur.Category == "backlog" && to.Key != cur.Status:
		out = append(out, step(from, to, "backlog"))
	}
	return out
}

// withPlacing adds the coming to a project and the change of the sprint: they go before the status that follows from
// them, after what the project the issue leaves is asked.
func (u *upd) withPlacing(status []ruleStep) []ruleStep {
	cur, next := u.d.cur, u.d.next
	from, to := u.curWF.Status(cur.Status), u.nextWF.Status(next.Status)
	moved := next.Project != cur.Project
	at := *next
	here := ruleStep{state: &at, from: from, to: to, simple: u.nextWF.Project != ""}
	there := here
	if moved {
		left := *next
		left.Project, left.Key, left.FixVersion = cur.Project, cur.Key, cur.FixVersion
		there.state, there.simple = &left, u.curWF.Project != ""
	}
	var out []ruleStep
	if moved && len(status) > 0 && status[0].state.Project == cur.Project {
		out, status = append(out, status[0]), status[1:]
	}
	// a closed sprint is over: what is opened again only stops being a part of it
	if cur.SprintID != nil && cur.SprintState != "closed" && OptID(next.SprintID) != OptID(cur.SprintID) {
		there.event, there.sprint, there.why = luaapi.EventSprintLeave, cur.SprintName, luaapi.WhyRemoved
		switch {
		case next.SprintID != nil:
			there.why = luaapi.WhyMoved
		case next.NextSprint:
			there.why = luaapi.WhyPostponed
		}
		out = append(out, there)
	}
	if moved {
		here.event, here.from = luaapi.EventCreate, nil
		out = append(out, here)
	}
	if next.SprintID != nil && (moved || OptID(next.SprintID) != OptID(cur.SprintID)) {
		here.event, here.sprint = luaapi.EventSprintEnter, next.SprintName
		out = append(out, here)
	}
	return append(out, status...)
}

func (u *upd) finish() error {
	d := u.d
	d.comment = strings.TrimSpace(u.p.Comment)
	if err := CheckText(i18n.Key("err.w.comment"), d.comment); err != nil {
		return err
	}
	if len(d.events) == 0 && d.comment == "" && !d.parent.changed {
		d.noop = true
		return nil
	}
	if (len(d.events) > 0 || d.parent.changed) && d.cur.ProjectArchived {
		return i18n.Invalid("err.task.archived_project", d.cur.Project, d.cur.ID)
	}
	return nil
}

// Решений здесь нет.
func (d *decision) write(ctx context.Context, tx Tx, id int64) error {
	if len(d.events) > 0 {
		if !d.unsaved {
			if err := tx.Save(ctx, id, *d.next); err != nil {
				return err
			}
		}
		if d.relink {
			if err := tx.LinkAssignee(ctx, id); err != nil {
				return err
			}
		}
		if d.typeChanged {
			if err := CheckTypes(ctx, tx, id); err != nil {
				return err
			}
		}
		if d.tagsChanged {
			if err := tx.ReplaceTags(ctx, id, d.tags); err != nil {
				return err
			}
		}
		for i, e := range d.events {
			entry := &EntryAppended{Task: id, Author: d.author, Event: e}
			if err := tx.Emit(ctx, entry); err != nil {
				return err
			}
			if i == d.descEvent {
				if err := tx.Emit(ctx, &Mentioned{Task: id, Entry: entry.ID, Author: d.author, Text: d.next.Description, Prev: d.cur.Description}); err != nil {
					return err
				}
			}
		}
	} else if err := tx.Touch(ctx, id); err != nil {
		return err
	}
	if pc := d.parent; pc.changed {
		if pc.curParent != 0 {
			if err := RemoveParent(ctx, tx, pc.curParent, id, d.author); err != nil {
				return err
			}
		}
		if pc.new != 0 {
			if _, err := AddLink(ctx, tx, id, "subtask_of", pc.new, d.author); err != nil {
				return err
			}
		}
	}
	if d.comment != "" {
		if err := tx.Emit(ctx, &EntryAppended{Task: id, Author: d.author, Comment: d.comment}); err != nil {
			return err
		}
	}
	for _, e := range d.effects {
		if e.blockers != nil {
			if err := tx.Emit(ctx, &BlockerStateChanged{Blocker: id, Closed: *e.blockers, Author: d.author}); err != nil {
				return err
			}
		}
	}
	return nil
}
