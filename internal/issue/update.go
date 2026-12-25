package issue

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// State — задача, как её видит правка: то, что решения читают и что хранилище записывает целиком.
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
	NextSprint                             bool // ждёт ещё не заведённый спринт; SprintID тогда нет
	ExplicitMin                            *int
	WorkflowID                             int64
	ProjectArchived                        bool
	Custom, DoneAt, UpdatedAt, Rank        string
	Tags                                   []string // только то, что заполнил RunBatch
}

// Handle — ключ задачи, а без проекта — #номер.
func (s *State) Handle() string {
	if s.Key != "" {
		return s.Key
	}
	return "#" + strconv.FormatInt(s.ID, 10)
}

// Placed — состояние для правила «спринт ⇔ статус».
func (s *State) Placed() Placed {
	return Placed{Status: s.Status, StatusLabel: s.StatusLabel, Category: s.Category, SprintState: s.SprintState, Handle: s.Handle()}
}

// Update правит задачу одной единицей работы и возвращает принятые предупреждения DoR/DoD.
// before, если задан, зовётся внутри той же транзакции до правки: адаптер снимает там задачу «до».
func Update(ctx context.Context, r Repo, id int64, p Patch, before func(Tx) error) (warned []string, err error) {
	if err := r.CheckUpdate(ctx, id, p); err != nil {
		return nil, err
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

// Apply — правка внутри уже открытой единицы работы: её зовёт и пакетная правка, по задаче за раз.
func Apply(ctx context.Context, tx Tx, id int64, p Patch, warned *[]string) error {
	cur, err := tx.Current(ctx, id)
	if err != nil {
		return err
	}
	d, err := decide(ctx, tx, cur, p, warned)
	if err != nil || d.noop {
		return err
	}
	return d.write(ctx, tx, id)
}

// effect — действие после записи, которое решение только называет.
type effect struct {
	blockers *bool // закрытая/открытая задача сдвинула блокеры; true — закрыта
}

// decision — итог решения: что записать и что залогировать; сам по себе ничего не меняет.
type decision struct {
	noop        bool
	author      string
	cur, next   *State
	events      []i18n.M
	descEvent   int // номер события о правке описания: к нему — упоминания
	typeChanged bool
	tags        []string
	tagsChanged bool
	parent      parentChange
	comment     string
	effects     []effect
}

type parentChange struct {
	changed        bool
	curParent, new int64
}

// upd — ход одного решения: поля, место (проект, версия, спринт), статус, замки закрытого спринта,
// родитель, списки. Порядок шагов определяет, какой из двух отказов увидит клиент.
type upd struct {
	tx     Reads
	p      Patch
	warned *[]string
	d      *decision
	reason Paren

	curWF, nextWF *workflow.Workflow
	sprintEvent   int    // событие о смене спринта: статус по правилу «спринт ⇔ статус» пишется в него же
	sprintBare    i18n.M // оно же без пояснения: у составной записи пояснение стоит в конце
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
	for _, step := range []func(context.Context) error{u.fields, u.place, u.status, u.closedSprint, u.parent, u.checks} {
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
		v, err := NormType(*p.Type)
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
	if p.Assignee != nil && NormAssignee(*p.Assignee) != cur.Assignee {
		v := NormAssignee(*p.Assignee)
		u.change("Assignee", OptStr(cur.Assignee), OptStr(v))
		next.Assignee = v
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

// place — проект, версия и спринт. Проект и статус решаются вместе: перенос в проект с другим
// процессом — это и смена статуса, если такого статуса там нет.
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
		// Новый проект — новый ключ; прежний остаётся искомым (task_keys).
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
	// Версия — из проекта задачи. Перенос в другой проект снимает прежнюю,
	// если вместе с ним не указана версия нового.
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
			next.FixVersionID = want
		}
	}
	// Спринт общий для всех проектов: не закрытый; перенос задачи в
	// другой проект спринта не меняет.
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
			next.SprintID, next.NextSprint = want, marked
		}
	}
	return nil
}

// status — целевой статус: явный, по правилу «спринт ⇔ статус» или по переезду в другой процесс.
func (u *upd) status(ctx context.Context) error {
	p, d, tx := u.p, u.d, u.tx
	cur, next := d.cur, d.next
	curWF, nextWF := u.curWF, u.nextWF

	curSt := curWF.Status(cur.Status)
	if curSt == nil { // статус не из своего процесса — так быть не должно, но не падаем
		curSt = &workflow.WStatus{Key: cur.Status, Label: cur.Status, Category: cur.Category}
	}
	target := cur.Status
	if p.Status != nil && *p.Status != "" {
		target = *p.Status
	}
	var why Paren
	bySprint := false
	// Спринт сменился явно, статус не задан (или задан тот же, что сейчас) —
	// правило «спринт ⇔ статус». Перенос в другой проект спринт не меняет и правило не запускает;
	// тот же статус не отключает замки.
	statusGiven := p.Status != nil && *p.Status != "" && *p.Status != cur.Status
	// Отметка «следующий спринт» — тот же выход из спринта: начатую задачу по тому же правилу не пускает.
	marking := next.NextSprint && !cur.NextSprint
	if !statusGiven && p.Sprint != nil && nextWF.ID == curWF.ID && (OptID(next.SprintID) != OptID(cur.SprintID) || marking) {
		to, err := SprintMoveStatus(nextWF, cur.Placed(), next.SprintID)
		if err != nil && p.LeaveStarted && next.SprintID == nil && !workflow.IsClosed(cur.Category) {
			to, err = "", nil
		}
		if err != nil {
			return err
		}
		if to != "" {
			target, bySprint = to, true
		}
	}
	// Явный статус вместе со входом в спринт: шаг sprint применяется первым
	// (Backlog → To Do), переход state проверяется от него, если оттуда он есть.
	from, stepTo := cur.Status, ""
	if statusGiven && p.Sprint != nil && next.SprintID != nil && OptID(next.SprintID) != OptID(cur.SprintID) && nextWF.ID == curWF.ID {
		if to, err := SprintMoveStatus(nextWF, cur.Placed(), next.SprintID); err == nil && to != "" && to != cur.Status && nextWF.Status(to) != nil && nextWF.CanMove(to, target) {
			from, stepTo = to, to
		}
	}
	if nextWF.ID == curWF.ID {
		// Тот же процесс: обычный переход.
		if nextWF.Status(target) == nil {
			return nextWF.UnknownStatusErr(target)
		}
		// S3: явный статус не обходит замки спринта. Незавершённую задачу нельзя
		// «закрыть и выйти» из идущего спринта, а Backlog-задача не живёт в спринте.
		if statusGiven && p.Sprint != nil && OptID(next.SprintID) != OptID(cur.SprintID) {
			tc := nextWF.Status(target).Category
			if cur.SprintState == "active" && next.SprintID == nil && workflow.IsClosed(tc) {
				return i18n.Invalid("err.task.in_active_sprint", cur.Handle(), cur.SprintName)
			}
			if next.SprintID != nil && tc == "backlog" && !workflow.IsClosed(cur.Category) {
				lb := nextWF.Status(target).Label
				return i18n.Invalid("err.task.sprint_status", cur.Handle(), lb, lb)
			}
		}
		if !nextWF.CanMove(from, target) {
			return nextWF.TransitionErr(from, target)
		}
	} else {
		// Другой процесс. Карточка встаёт туда, куда её отвёл бы переезд
		// (тот же ключ, иначе та же категория); явный статус — только этот же
		// или один разрешённый шаг от него в новом процессе. И если шаг меняет
		// категорию, такой шаг должен разрешать и старый процесс — иначе
		// «уйти в свободный процесс и вернуться» обходило бы строгий.
		mapped := nextWF.MapTo(*curSt)
		if p.Status == nil || *p.Status == "" {
			target = mapped
		}
		ts := nextWF.Status(target)
		if ts == nil {
			return nextWF.UnknownStatusErr(target)
		}
		// Как и в одном процессе: Backlog-задача не живёт в спринте — карточка не
		// должна оказаться в Backlog внутри спринта после переезда.
		if next.SprintID != nil && ts.Category == "backlog" && !workflow.IsClosed(cur.Category) {
			return i18n.Invalid("err.task.sprint_status_new", cur.Handle(), ts.Label, ts.Label)
		}
		if target != mapped && !nextWF.CanMove(mapped, target) {
			return i18n.Invalid("err.task.move_project_wf",
				nextWF.Name, nextWF.Status(mapped).Label, ts.Label, workflow.StatusNames(append([]workflow.WStatus{*nextWF.Status(mapped)}, nextWF.AllowedFrom(mapped)...)))
		}
		if ts.Category != curSt.Category && !curWF.Free() && !curWF.ReachesCategory(cur.Status, ts.Category) {
			return i18n.Invalid("err.task.move_out_wf",
				curWF.Name, curSt.Label, workflow.CategoryLabel(ts.Category), workflow.StatusNames(curWF.AllowedFrom(cur.Status)))
		}
		why = Paren{Ev("ev.why_move_wf", nextWF.Name)}
	}
	nextSt := nextWF.Status(target)
	if next.NextSprint && workflow.IsClosed(nextSt.Category) {
		if marking {
			return i18n.Invalid("err.sprint.next_closed", cur.Handle())
		}
		next.NextSprint = false
		u.change("Sprint", i18n.Key("ev.v.next_sprint"), i18n.Key("ev.v.backlog"))
	}
	// Смена статуса — и смена ключа, и смена категории при том же ключе
	// (перенос в процесс, где у того же ключа другой смысл).
	if target == cur.Status && nextSt.Category == cur.Category {
		return nil
	}
	next.Status = target
	next.Category = nextSt.Category
	notes := append(append(Paren{}, why...), u.reason...)
	status := func(from, to St, n Paren) i18n.M { return Ev("ev.chg", Fld("State"), from, to, n) }
	// Шаг sprint и шаг state — отдельные изменения «State» одной записи.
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
		// Одна запись и одно уведомление: «Sprint: — → Sprint 4, State: Backlog → To Do».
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

// closedSprint — закрытый спринт — история: пока задача в нём сделана (или отменена), её из
// него не переносят и SP не меняют. Переоткрытая вынимается из него и планируется заново;
// отчёт закрытого читает замороженный sprint_tasks.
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
			next.SprintID = nil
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

// parent — родитель: связь subtask_of, прежнюю снять, новую поставить теми же проверками,
// что и POST /links (цикл, эпик без родителя, архив).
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

// checks — отметки списков запроса, затем единственная проверка DoR/DoD на смене категории:
// «отметить и закрыть» — один вызов.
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
	if next.Category != cur.Category {
		evs, err := CheckTransition(ctx, u.tx, u.p.AckWarnings, u.warned, next.Project, next.Custom, cur.Category, next.Category, cur.Handle())
		if err != nil {
			return err
		}
		d.events = append(d.events, evs...)
	}
	return nil
}

// finish — комментарий и «ничего не поменялось»; правка архивного проекта — отказ.
func (u *upd) finish() error {
	d := u.d
	d.comment = strings.TrimSpace(u.p.Comment)
	if err := CheckText(i18n.Key("err.w.comment"), d.comment); err != nil {
		return err
	}
	if len(d.events) == 0 && d.comment == "" && !d.parent.changed {
		d.noop = true // ничего не поменялось — и в журнал писать нечего
		return nil
	}
	if (len(d.events) > 0 || d.parent.changed) && d.cur.ProjectArchived {
		return i18n.Invalid("err.task.archived_project", d.cur.Project, d.cur.ID)
	}
	return nil
}

// write применяет решение: строка задачи, теги, события с упоминаниями, связь с родителем,
// комментарий и последствия. Решений здесь нет.
func (d *decision) write(ctx context.Context, tx Tx, id int64) error {
	if len(d.events) > 0 {
		if err := tx.Save(ctx, id, *d.next); err != nil {
			return err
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
