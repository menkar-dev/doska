package issue

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Процессы: создание, правка с планом переезда карточек, смена процесса проекта, удаление. Статус имеет
// неизменный ключ и категорию; вся логика доски идёт по категории, а не по ключу.

// WorkflowInput — процесс целиком, как его присылает редактор.
type WorkflowInput struct {
	Name        string                `json:"name"`
	Statuses    []workflow.WStatus    `json:"statuses"`
	Transitions []workflow.Transition `json:"transitions"`
	Mapping     map[string]string     `json:"mapping"` // удаляемый статус → куда карточки
	DryRun      bool                  `json:"dry_run"`
	Author      string                `json:"author"`
	CopyFrom    int64                 `json:"copy_from"` // только при создании
	// NoMoves — применять, только если ни одна карточка не переезжает; проверяется в транзакции
	// после пересчёта плана. REST не ставит.
	NoMoves bool `json:"-"`
}

// ProjectWorkflowInput — смена процесса проекта.
type ProjectWorkflowInput struct {
	WorkflowID int64             `json:"workflow_id"`
	Mapping    map[string]string `json:"mapping"` // статус старого процесса → статус нового
	DryRun     bool              `json:"dry_run"`
	Author     string            `json:"author"`
	NoMoves    bool              `json:"-"` // как у WorkflowInput
}

// Move — сколько карточек переедет из статуса в статус.
type Move struct {
	From      string             `json:"from"`
	FromLabel string             `json:"from_label"`
	To        string             `json:"to"`
	ToLabel   string             `json:"to_label"`
	Count     int                `json:"count"`
	Required  bool               `json:"required"` // без явного mapping не применится
	Options   []workflow.WStatus `json:"options"`
	// Категории до и после: при том же ключе From == To переезд — это смена
	// категории (статус остался, а смысл его другой).
	FromCategory string `json:"from_category"`
	ToCategory   string `json:"to_category"`
}

// Moves — переезд что-то меняет: другой статус или другая категория.
func (m Move) Moves() bool { return m.From != m.To || m.FromCategory != m.ToCategory }

// NoMovesCheck — отказ, если у плана есть реальный переезд карточек.
func NoMovesCheck(moves []Move) error {
	n := 0
	for _, m := range moves {
		if m.Moves() {
			n += m.Count
		}
	}
	if n > 0 {
		return i18n.Invalid("err.mcp.workflow_apply", n)
	}
	return nil
}

// WorkflowPlan — предпросмотр (и итог) изменения: что поменяется и куда поедут карточки.
type WorkflowPlan struct {
	Changes []string `json:"changes"`
	Ev      []i18n.M `json:"-"` // те же изменения событиями: в журнал настроек и в Changes на языке запроса
	Moves   []Move   `json:"moves"`
	Moved   int      `json:"moved"`
	Applied bool     `json:"applied"`
	Backup  string   `json:"backup,omitempty"`
	// Skipped — карточки архивных проектов, которых изменение не коснулось:
	// они только для чтения.
	Skipped int `json:"skipped_archived"`
}

// Render — Changes текстом на языке читателя; nil остаётся nil.
func (p *WorkflowPlan) Render(lang string) *WorkflowPlan {
	if p == nil {
		return nil
	}
	p.Changes = make([]string, len(p.Ev))
	for i, e := range p.Ev {
		p.Changes[i] = e.Text(lang)
	}
	return p
}

// MoveScope — какие карточки переезжают: все процесса или все проекта.
type MoveScope struct {
	Workflow int64
	Project  string
}

// MovableTask — карточка к переезду и её прежняя метка закрытия (nil — не стояла).
type MovableTask struct {
	ID     int64
	DoneAt *string
}

// WorkflowReads — чтения сценариев процессов.
type WorkflowReads interface {
	// LoadWorkflow — процесс с проектами; нет такого — NotFound.
	LoadWorkflow(id int64) (*workflow.Workflow, error)
	DefaultWorkflowID() (int64, error)
	// WorkflowOf — процесс проекта; нет проекта — NotFound.
	WorkflowOf(project string) (*workflow.Workflow, error)
	// StatusCounts — карточек в каждом статусе процесса: archived=false — в живых проектах, true — в архивных.
	StatusCounts(wid int64, archived bool) (map[string]int, error)
	// ProjectStatusCounts — карточек проекта в каждом статусе.
	ProjectStatusCounts(project string) (map[string]int, error)
	WorkflowNameTaken(name string, except int64) (bool, error)
	// ArchivedIn — карточки архивных проектов процесса wid в этих статусах.
	ArchivedIn(wid int64, statuses []string) ([]Ref, error)
	// MovableTasks — карточки статуса из живых проектов в области scope.
	MovableTasks(status string, scope MoveScope) ([]MovableTask, error)
	// ClosedSprintOf — имя закрытого спринта, в котором лежит задача; found == false — не лежит.
	ClosedSprintOf(task int64) (name string, found bool, err error)
}

// WorkflowWrites — записи сценариев процессов.
type WorkflowWrites interface {
	InsertWorkflow(name string) (int64, error)
	// WriteStatuses переписывает статусы и переходы процесса: удалённые статусы к этому моменту уже без карточек.
	WriteStatuses(wid int64, ss []workflow.WStatus, tr []workflow.Transition) error
	// UpsertStatuses ставит новые статусы за пределами порядка, чтобы карточки было куда перевезти.
	UpsertStatuses(wid int64, ss []workflow.WStatus) error
	RenameWorkflow(id int64, name string) error
	RemoveWorkflow(id int64) error
	SetProjectWorkflow(project string, wid int64) error
	// SetStatus переводит карточку: статус, метка закрытия (nil — снять) и updated_at.
	SetStatus(task int64, status string, doneAt *string) error
	DetachSprint(task int64) error
	// Step — точка отказа посреди применения: тест роняет её, остальные ничего не делают.
	Step(name string) error
}

// WorkflowSubject — адресат записи журнала настроек о процессе.
func WorkflowSubject(id int64) string { return "workflow:" + strconv.FormatInt(id, 10) }

func validateWorkflow(in *WorkflowInput) error {
	var err error
	if in.Name, err = CheckName(i18n.Key("err.w.workflow_name"), in.Name, 80); err != nil {
		return err
	}
	if len(in.Statuses) == 0 {
		return i18n.Invalid("err.wf.no_statuses")
	}
	seen := map[string]bool{}
	backlog := false
	for i := range in.Statuses {
		st := &in.Statuses[i]
		st.Key = strings.TrimSpace(st.Key)
		if !reStatusKey.MatchString(st.Key) {
			return i18n.Invalid("err.wf.status_key", st.Key)
		}
		if seen[st.Key] {
			return i18n.Invalid("err.wf.status_twice", st.Key)
		}
		seen[st.Key] = true
		if st.Label, err = CheckName(i18n.M{Key: "err.w.status_label", Args: []any{st.Key}}, st.Label, 60); err != nil {
			return err
		}
		if st.Color, err = NormColor(st.Color); err != nil {
			return err
		}
		if !workflow.ValidCategory(st.Category) {
			return i18n.Invalid("err.wf.status_category", st.Key, st.Category)
		}
		if st.Category == "backlog" {
			backlog = true
		}
		if st.WIP != nil && *st.WIP <= 0 {
			st.WIP = nil
		}
		if st.WaitsOwner && st.Category != "waiting" {
			return i18n.Invalid("err.wf.waits_owner", st.Key)
		}
		if st.Queue && st.Category != "active" {
			return i18n.Invalid("err.wf.queue", st.Key)
		}
	}
	if !backlog {
		return i18n.Invalid("err.wf.need_backlog")
	}
	var tr []workflow.Transition
	dup := map[workflow.Transition]bool{}
	for _, t := range in.Transitions {
		if !seen[t.From] || !seen[t.To] {
			return i18n.Invalid("err.wf.transition_no_status", t.From, t.To)
		}
		if t.From == t.To || dup[t] {
			continue
		}
		dup[t] = true
		tr = append(tr, t)
	}
	in.Transitions = tr
	return nil
}

// planMoves — куда поедут карточки из статусов from (с их числом) в процесс to. mapping задаёт явно; без
// него — то же имя или та же категория. required — статусы, для которых явный выбор обязателен при применении.
func planMoves(from []workflow.WStatus, counts map[string]int, to *workflow.Workflow, mapping map[string]string, required func(workflow.WStatus) bool) ([]Move, error) {
	var moves []Move
	for _, st := range from {
		n := counts[st.Key]
		if n == 0 {
			continue
		}
		target, explicit := mapping[st.Key]
		if !explicit {
			target = to.MapTo(st)
		}
		ts := to.Status(target)
		if ts == nil {
			return nil, to.UnknownStatusErr(target)
		}
		moves = append(moves, Move{From: st.Key, FromLabel: st.Label, To: target, ToLabel: ts.Label, Count: n,
			Required: required(st) && !explicit, Options: to.Statuses, FromCategory: st.Category, ToCategory: ts.Category})
	}
	return moves, nil
}

// applyMoves переводит карточки по плану: статус, done_at по категории, updated_at и событие на каждой.
// Намеренно без проверки DoR/DoD: смена процесса — административная операция.
func applyMoves(tx AdminTx, moves []Move, to *workflow.Workflow, scope MoveScope, author string, why i18n.M) (int, error) {
	moved := 0
	for _, m := range moves {
		if !m.Moves() {
			continue
		}
		ts := to.Status(m.To)
		// Задачи архивных проектов только для чтения: их не трогаем (план считает их в Skipped, а удалить
		// статус с ними не даёт).
		rows, err := tx.MovableTasks(m.From, scope)
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			var doneAt *string
			if workflow.IsClosed(ts.Category) {
				now := tx.Stamp()
				doneAt = &now
				if r.DoneAt != nil {
					doneAt = r.DoneAt
				}
			}
			if err := tx.SetStatus(r.ID, m.To, doneAt); err != nil {
				return 0, err
			}
			text := Ev("ev.status_remap", St{Key: m.From, Lab: m.FromLabel}, StOf(to, ts), why)
			if m.From == m.To {
				text = Ev("ev.status_cat", StOf(to, ts), Cat(m.FromCategory), Cat(m.ToCategory), why)
			}
			if err := tx.Emit(&EntryAppended{Task: r.ID, Author: author, Event: text}); err != nil {
				return 0, err
			}
			if workflow.IsClosed(m.FromCategory) != workflow.IsClosed(ts.Category) {
				if err := tx.Emit(&BlockerStateChanged{Blocker: r.ID, Closed: workflow.IsClosed(ts.Category), Author: author}); err != nil {
					return 0, err
				}
			}
			if workflow.IsClosed(m.FromCategory) && !workflow.IsClosed(ts.Category) {
				if err := detachFromClosedSprint(tx, r.ID, author, why); err != nil {
					return 0, err
				}
			}
			moved++
		}
	}
	return moved, nil
}

// detachFromClosedSprint — переоткрытая задача выходит из закрытого спринта: его состав заморожен,
// а задача снова планируется.
func detachFromClosedSprint(tx AdminTx, id int64, author string, why i18n.M) error {
	name, found, err := tx.ClosedSprintOf(id)
	if err != nil || !found {
		return err
	}
	if err := tx.DetachSprint(id); err != nil {
		return err
	}
	return tx.Emit(&EntryAppended{Task: id, Author: author, Event: SprintDetached(name, why)})
}

// archivedReopen — правка процесса не должна переоткрыть задачи архивных проектов: они только для
// чтения, а сделанная задача стала бы открытой внутри закрытого спринта.
func archivedReopen(tx WorkflowReads, cur, next *workflow.Workflow) error {
	var keys, names []string
	for _, st := range cur.Statuses {
		ns := next.Status(st.Key)
		if !workflow.IsClosed(st.Category) || ns == nil || workflow.IsClosed(ns.Category) {
			continue
		}
		keys = append(keys, st.Key)
		names = append(names, "«"+st.Label+"»")
	}
	if len(keys) == 0 {
		return nil
	}
	refs, err := tx.ArchivedIn(cur.ID, keys)
	if err != nil || len(refs) == 0 {
		return err
	}
	var hs []string
	for i, r := range refs {
		if i == 10 {
			hs = append(hs, fmt.Sprintf("and %d more", len(refs)-10))
			break
		}
		h := r.Key
		if h == "" {
			h = "#" + strconv.FormatInt(r.ID, 10)
		}
		hs = append(hs, h)
	}
	return i18n.Invalid("err.wf.reopen_archived", strings.Join(hs, ", "), strings.Join(names, ", "))
}

// snapshotBefore — резервная копия перед переездом карточек: только если какая-то едет.
func snapshotBefore(ctx context.Context, r AdminRepo, plan *WorkflowPlan) error {
	if !r.HasBackup() {
		return nil
	}
	for _, m := range plan.Moves {
		if m.Moves() && m.Count > 0 {
			if err := r.Backup(ctx); err != nil {
				return i18n.NewMsg(nil, "err.backup.before_migration", []any{i18n.Nested(err)})
			}
			plan.Backup = "ok"
			return nil
		}
	}
	return nil
}

func describeStatuses(ss []workflow.WStatus) string {
	parts := make([]string, len(ss))
	for i, st := range ss {
		parts[i] = fmt.Sprintf("%s «%s» [%s]", st.Key, st.Label, st.Category)
	}
	return strings.Join(parts, ", ")
}

// diffWorkflow — человеческое описание правки процесса для журнала и предпросмотра.
func diffWorkflow(cur *workflow.Workflow, in *WorkflowInput) []i18n.M {
	var ch []i18n.M
	if cur.Name != in.Name {
		ch = append(ch, Ev("ev.name_change", cur.Name, in.Name))
	}
	newKeys := map[string]bool{}
	for _, st := range in.Statuses {
		newKeys[st.Key] = true
		old := cur.Status(st.Key)
		if old == nil {
			ch = append(ch, Ev("au.wf_status_added", st.Key, st.Label, Cat(st.Category)))
			continue
		}
		if old.Label != st.Label {
			ch = append(ch, Ev("au.wf_status_renamed", st.Key, old.Label, st.Label))
		}
		if old.Category != st.Category {
			ch = append(ch, Ev("au.wf_status_cat", st.Key, Cat(old.Category), Cat(st.Category)))
		}
		if old.Color != st.Color {
			ch = append(ch, Ev("au.wf_status_color", st.Key, OptStr(old.Color), OptStr(st.Color)))
		}
		if OptInt(old.WIP) != OptInt(st.WIP) {
			ch = append(ch, Ev("au.wf_status_wip", st.Key, OptInt(old.WIP), OptInt(st.WIP)))
		}
		if old.Queue != st.Queue {
			ch = append(ch, Ev("au.wf_status_queue", st.Key, yesNo(old.Queue), yesNo(st.Queue)))
		}
	}
	for _, st := range cur.Statuses {
		if !newKeys[st.Key] {
			ch = append(ch, Ev("au.wf_status_removed", st.Key, st.Label))
		}
	}
	var curOrder, newOrder []string
	for _, st := range cur.Statuses {
		if newKeys[st.Key] {
			curOrder = append(curOrder, st.Key)
		}
	}
	for _, st := range in.Statuses {
		if cur.Status(st.Key) != nil {
			newOrder = append(newOrder, st.Key)
		}
	}
	if strings.Join(curOrder, ",") != strings.Join(newOrder, ",") {
		ch = append(ch, Ev("au.wf_order", strings.Join(newOrder, ", ")))
	}
	trs := func(ts []workflow.Transition) string {
		parts := make([]string, len(ts))
		for i, t := range ts {
			parts[i] = t.From + "→" + t.To
		}
		sort.Strings(parts)
		if len(parts) == 0 {
			return ""
		}
		return strings.Join(parts, " ")
	}
	trsText := func(s string) any {
		if s == "" {
			return i18n.Key("au.wf_free")
		}
		return s
	}
	if a, b := trs(cur.Transitions), trs(in.Transitions); a != b {
		ch = append(ch, Ev("au.wf_transitions", trsText(a), trsText(b)))
	}
	return ch
}

func yesNo(b bool) i18n.K {
	if b {
		return i18n.Key("ev.v.yes")
	}
	return i18n.Key("ev.v.no")
}

func planWorkflow(q WorkflowReads, cur, next *workflow.Workflow, in *WorkflowInput) (*WorkflowPlan, error) {
	counts, err := q.StatusCounts(cur.ID, false)
	if err != nil {
		return nil, err
	}
	archived, err := q.StatusCounts(cur.ID, true)
	if err != nil {
		return nil, err
	}
	var removed, recat []workflow.WStatus
	skipped := 0
	for _, st := range cur.Statuses {
		ns := next.Status(st.Key)
		switch {
		case ns == nil:
			if n := archived[st.Key]; n > 0 {
				return nil, i18n.Invalid("err.wf.holds_archived", st.Label, n)
			}
			removed = append(removed, st)
		case ns.Category != st.Category:
			// Тот же статус, другая категория: для карточек это переезд — done_at, блокеры, доска, — со
			// снимком и событием на каждой.
			recat = append(recat, st)
			skipped += archived[st.Key]
		}
	}
	for k := range in.Mapping {
		if next.Status(k) != nil {
			delete(in.Mapping, k) // статус остаётся — его карточки никуда не едут
		}
	}
	moves, err := planMoves(removed, counts, next, in.Mapping, func(workflow.WStatus) bool { return true })
	if err != nil {
		return nil, err
	}
	re, err := planMoves(recat, counts, next, nil, func(workflow.WStatus) bool { return false })
	if err != nil {
		return nil, err
	}
	return &WorkflowPlan{Ev: diffWorkflow(cur, in), Moves: append(moves, re...), Skipped: skipped}, nil
}

func planProject(q WorkflowReads, key string, in *ProjectWorkflowInput) (*WorkflowPlan, [2]*workflow.Workflow, error) {
	var ws [2]*workflow.Workflow
	cur, err := q.WorkflowOf(key)
	if err != nil {
		return nil, ws, err
	}
	next, err := q.LoadWorkflow(in.WorkflowID)
	if err != nil {
		return nil, ws, err
	}
	ws = [2]*workflow.Workflow{cur, next}
	counts, err := q.ProjectStatusCounts(key)
	if err != nil {
		return nil, ws, err
	}
	moves, err := planMoves(cur.Statuses, counts, next, in.Mapping, func(st workflow.WStatus) bool { return next.Status(st.Key) == nil })
	if err != nil {
		return nil, ws, err
	}
	plan := &WorkflowPlan{Moves: moves}
	if cur.ID == next.ID {
		plan.Ev = []i18n.M{Ev("au.plan_same")}
		plan.Moves = nil
	} else {
		plan.Ev = []i18n.M{Ev("au.plan_project", key, cur.Name, next.Name)}
	}
	return plan, ws, nil
}

// CreateWorkflow — новый процесс: копия существующего (copy_from) или переданный целиком; возвращает его номер.
func CreateWorkflow(ctx context.Context, r AdminRepo, in WorkflowInput) (int64, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
	if in.CopyFrom != 0 {
		src, err := r.Reads().LoadWorkflow(in.CopyFrom)
		if err != nil {
			return 0, err
		}
		in.Statuses, in.Transitions = src.Statuses, src.Transitions
	}
	if err := validateWorkflow(&in); err != nil {
		return 0, err
	}
	var id int64
	err := r.Write(ctx, func(tx AdminTx) error {
		taken, _ := tx.WorkflowNameTaken(in.Name, 0)
		if taken {
			return i18n.Conflict("err.conflict.workflow_exists", in.Name)
		}
		var err error
		if id, err = tx.InsertWorkflow(in.Name); err != nil {
			return err
		}
		if err := tx.WriteStatuses(id, in.Statuses, in.Transitions); err != nil {
			return err
		}
		return tx.Audit(in.Author, WorkflowSubject(id), Ev("au.wf_created", in.Name, describeStatuses(in.Statuses)))
	})
	return id, err
}

// SaveWorkflow — правка процесса целиком. Применение — после резервной копии, одной транзакцией.
func SaveWorkflow(ctx context.Context, r AdminRepo, id int64, in WorkflowInput) (*WorkflowPlan, error) {
	p, err := saveWorkflow(ctx, r, id, in)
	return p.Render(i18n.LangOfCtx(ctx)), err
}

func saveWorkflow(ctx context.Context, r AdminRepo, id int64, in WorkflowInput) (*WorkflowPlan, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := validateWorkflow(&in); err != nil {
		return nil, err
	}
	in.Author = AuthorOr(in.Author)
	cur, err := r.Reads().LoadWorkflow(id)
	if err != nil {
		return nil, err
	}
	next := &workflow.Workflow{ID: id, Name: in.Name, Statuses: in.Statuses, Transitions: in.Transitions}
	plan, err := planWorkflow(r.Reads(), cur, next, &in)
	if err != nil {
		return nil, err
	}
	if in.DryRun {
		return plan, nil
	}
	for _, m := range plan.Moves {
		if m.Required {
			return plan, i18n.Invalid("err.wf.delete_mapping_suggest", m.FromLabel, m.Count, m.To)
		}
	}
	if err := snapshotBefore(ctx, r, plan); err != nil {
		return nil, err
	}
	err = r.Write(ctx, func(tx AdminTx) error {
		// Перечитываем внутри транзакции: между предпросмотром и записью кто-то мог перевести карточки.
		cur, err := tx.LoadWorkflow(id)
		if err != nil {
			return err
		}
		p, err := planWorkflow(tx, cur, next, &in)
		if err != nil {
			return err
		}
		for _, m := range p.Moves {
			if m.Required {
				return i18n.Invalid("err.wf.delete_mapping", m.FromLabel, m.Count)
			}
		}
		if in.NoMoves {
			if err := NoMovesCheck(p.Moves); err != nil {
				return err
			}
		}
		if err := archivedReopen(tx, cur, next); err != nil {
			return err
		}
		if taken, _ := tx.WorkflowNameTaken(in.Name, id); taken {
			return i18n.Conflict("err.conflict.workflow_exists", in.Name)
		}
		// Сначала новые статусы (куда поедут карточки), потом переезд, потом удаление старых.
		if err := tx.UpsertStatuses(id, in.Statuses); err != nil {
			return err
		}
		moved, err := applyMoves(tx, p.Moves, next, MoveScope{Workflow: id}, in.Author, Ev("ev.why_wf_edit", in.Name))
		if err != nil {
			return err
		}
		if err := tx.Step("workflow"); err != nil {
			return err
		}
		if err := tx.WriteStatuses(id, in.Statuses, in.Transitions); err != nil {
			return err
		}
		if err := tx.RenameWorkflow(id, in.Name); err != nil {
			return err
		}
		p.Moved, p.Applied, p.Backup = moved, true, plan.Backup
		*plan = *p
		text := Ev("au.wf_changed", in.Name, joinWith("; ", p.Ev...))
		if len(p.Ev) == 0 {
			text = Ev("au.wf_unchanged", in.Name)
		}
		var tail any = ""
		if moved > 0 {
			tail = Ev("au.wf_moved_tail", moved)
		}
		return tx.Audit(in.Author, WorkflowSubject(id), Ev("au.wf_saved", text, tail))
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// DeleteWorkflow — только неиспользуемый и не процесс по умолчанию.
func DeleteWorkflow(ctx context.Context, r AdminRepo, id int64, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		w, err := tx.LoadWorkflow(id)
		if err != nil {
			return err
		}
		if w.Default {
			return i18n.Invalid("err.wf.delete_default", w.Name)
		}
		if len(w.Projects) > 0 {
			return i18n.Invalid("err.wf.in_use", w.Name, strings.Join(w.Projects, ", "))
		}
		if err := tx.RemoveWorkflow(id); err != nil {
			return err
		}
		return tx.Audit(author, WorkflowSubject(id), Ev("au.wf_deleted", w.Name))
	})
}

// SetProjectWorkflow переводит проект на другой процесс. Применение — после резервной копии, одной транзакцией.
func SetProjectWorkflow(ctx context.Context, r AdminRepo, key string, in ProjectWorkflowInput) (*WorkflowPlan, error) {
	p, err := setProjectWorkflow(ctx, r, key, in)
	return p.Render(i18n.LangOfCtx(ctx)), err
}

func setProjectWorkflow(ctx context.Context, r AdminRepo, key string, in ProjectWorkflowInput) (*WorkflowPlan, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	in.Author = AuthorOr(in.Author)
	plan, ws, err := planProject(r.Reads(), key, &in)
	if err != nil {
		return nil, err
	}
	if in.DryRun || ws[0].ID == ws[1].ID {
		return plan, nil // тот же процесс — менять и записывать в журнал нечего
	}
	for _, m := range plan.Moves {
		if m.Required {
			return plan, i18n.Invalid("err.wf.missing_suggest", m.FromLabel, m.Count, m.To)
		}
	}
	if err := snapshotBefore(ctx, r, plan); err != nil {
		return nil, err
	}
	err = r.Write(ctx, func(tx AdminTx) error {
		if err := CheckProjectWritable(tx, key); err != nil {
			return err
		}
		p, ws, err := planProject(tx, key, &in)
		if err != nil {
			return err
		}
		for _, m := range p.Moves {
			if m.Required {
				return i18n.Invalid("err.wf.missing", m.FromLabel)
			}
		}
		if in.NoMoves {
			if err := NoMovesCheck(p.Moves); err != nil {
				return err
			}
		}
		if err := tx.SetProjectWorkflow(key, in.WorkflowID); err != nil {
			return err
		}
		if err := tx.Step("project"); err != nil {
			return err
		}
		moved, err := applyMoves(tx, p.Moves, ws[1], MoveScope{Project: key}, in.Author, Ev("ev.why_project_wf", ws[0].Name, ws[1].Name))
		if err != nil {
			return err
		}
		p.Moved, p.Applied, p.Backup = moved, true, plan.Backup
		*plan = *p
		return tx.Audit(in.Author, ProjectSubject(key), Ev("au.project_wf", ws[0].Name, ws[1].Name, moved))
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}
