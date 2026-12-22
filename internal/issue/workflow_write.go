package issue

import (
	"context"
	"fmt"
	"slices"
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
	// IfSeen — процесс, каким его открыл редактор: изменённый с тех пор — отказ и в предпросмотре. nil — без проверки.
	IfSeen *WorkflowSeen `json:"-"`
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
	Archived  int                `json:"archived,omitempty"` // сверх Count: архивные проекты, едут только из удаляемого статуса
	Required  bool               `json:"required"`           // без явного mapping не применится
	Options   []workflow.WStatus `json:"options"`
	// Категории до и после: при том же ключе From == To переезд — это смена
	// категории (статус остался, а смысл его другой).
	FromCategory string `json:"from_category"`
	ToCategory   string `json:"to_category"`
	// FromWF — процесс статуса From: событие записывает статус номером.
	FromWF int64 `json:"-"`
}

// Moves — переезд что-то меняет: другой статус или другая категория.
func (m Move) Moves() bool { return m.From != m.To || m.FromCategory != m.ToCategory }

// NoMovesCheck — отказ, если у плана есть реальный переезд карточек.
func NoMovesCheck(moves []Move) error {
	n := 0
	for _, m := range moves {
		if m.Moves() {
			n += m.Count + m.Archived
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
	// NeedBacklog — в процессе не осталось статуса категории backlog: план показан, сохранить нельзя,
	// пока один из оставшихся её не получит.
	NeedBacklog bool `json:"need_backlog,omitempty"`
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

// MoveOps — то, чем переезд карточек при смене процесса трогает задачи, а не таблицы процессов:
// уйдёт вместе с переводом домена задач.
type MoveOps interface {
	// ClosedSprintOf — имя закрытого спринта, в котором лежит задача; found == false — не лежит.
	ClosedSprintOf(ctx context.Context, task int64) (name string, found bool, err error)
	// SetStatus переводит карточку: статус, метка закрытия (nil — снять) и updated_at.
	SetStatus(ctx context.Context, task int64, status string, doneAt *string) error
	DetachSprint(ctx context.Context, task int64) error
	// RemapStatuses после смены процесса проекта переназначает номера статусов его задач: статус с тем же ключом в
	// новом процессе (from → to) занимает его место, остальные доедут переездом.
	RemapStatuses(ctx context.Context, project string, from, to int64) error
}

// WorkflowSubject — адресат записи журнала настроек о процессе.
func WorkflowSubject(id int64) string { return "workflow:" + strconv.FormatInt(id, 10) }

func validateWorkflow(in *WorkflowInput) error {
	backlog, err := checkWorkflow(in)
	if err == nil && !backlog {
		err = i18n.Invalid("err.wf.need_backlog")
	}
	return err
}

// checkWorkflow — всё, кроме обязательного статуса категории backlog: есть ли он, говорит backlog.
func checkWorkflow(in *WorkflowInput) (backlog bool, err error) {
	if in.Name, err = CheckName(i18n.Key("err.w.workflow_name"), in.Name, 80); err != nil {
		return false, err
	}
	if len(in.Statuses) == 0 {
		return false, i18n.Invalid("err.wf.no_statuses")
	}
	seen := map[string]bool{}
	for i := range in.Statuses {
		st := &in.Statuses[i]
		st.Key = strings.TrimSpace(st.Key)
		if !reStatusKey.MatchString(st.Key) {
			return false, i18n.Invalid("err.wf.status_key", st.Key)
		}
		if seen[st.Key] {
			return false, i18n.Invalid("err.wf.status_twice", st.Key)
		}
		seen[st.Key] = true
		if st.Label, err = CheckName(i18n.M{Key: "err.w.status_label", Args: []any{st.Key}}, st.Label, 60); err != nil {
			return false, err
		}
		if st.Color, err = NormColor(st.Color); err != nil {
			return false, err
		}
		if !workflow.ValidCategory(st.Category) {
			return false, i18n.Invalid("err.wf.status_category", st.Key, st.Category)
		}
		if st.Category == "backlog" {
			backlog = true
		}
		if st.WIP != nil && *st.WIP <= 0 {
			st.WIP = nil
		}
		if st.WaitsOwner && st.Category != "waiting" {
			return false, i18n.Invalid("err.wf.waits_owner", st.Key)
		}
		if st.Queue && st.Category != "active" {
			return false, i18n.Invalid("err.wf.queue", st.Key)
		}
	}
	var tr []workflow.Transition
	dup := map[workflow.Transition]bool{}
	for _, t := range in.Transitions {
		if !seen[t.From] || !seen[t.To] {
			return false, i18n.Invalid("err.wf.transition_no_status", t.From, t.To)
		}
		if t.From == t.To || dup[t] {
			continue
		}
		dup[t] = true
		tr = append(tr, t)
	}
	in.Transitions = tr
	return backlog, nil
}

// planMoves — куда поедут карточки из статусов from (с их числом) в процесс to. mapping задаёт явно; без
// него — то же имя или та же категория. required — статусы, для которых явный выбор обязателен при применении.
func planMoves(fromWF int64, from []workflow.WStatus, counts, archived map[string]int, to *workflow.Workflow, mapping map[string]string, required func(workflow.WStatus) bool) ([]Move, error) {
	var moves []Move
	for _, st := range from {
		n, arch := counts[st.Key], archived[st.Key]
		if n+arch == 0 {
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
		moves = append(moves, Move{From: st.Key, FromLabel: st.Label, To: target, ToLabel: ts.Label, Count: n, Archived: arch,
			Required: required(st) && !explicit, Options: to.Statuses, FromCategory: st.Category, ToCategory: ts.Category, FromWF: fromWF})
	}
	return moves, nil
}

// applyMoves переводит карточки по плану: статус, done_at по категории, updated_at и событие на каждой.
// Намеренно без проверки DoR/DoD: смена процесса — административная операция.
func applyMoves(ctx context.Context, tx AdminTx, wf WorkflowTx, moves []Move, to *workflow.Workflow, scope MoveScope, author string, why i18n.M) (int, error) {
	moved := 0
	// Сначала смена категории: приехавшие в этот же статус карточки уже считались бы его старыми.
	moves = slices.Clone(moves)
	slices.SortStableFunc(moves, func(a, b Move) int {
		switch {
		case (a.From == a.To) == (b.From == b.To):
			return 0
		case a.From == a.To:
			return -1
		}
		return 1
	})
	for _, m := range moves {
		if !m.Moves() {
			continue
		}
		ts := to.Status(m.To)
		// Из удаляемого статуса уезжают и карточки архивных проектов; при смене категории их не трогаем
		// (план считает их в Skipped).
		scope.Archived = m.Archived > 0
		rows, err := wf.MovableTasks(ctx, m.From, scope)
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
			if err := tx.SetStatus(ctx, r.ID, m.To, doneAt); err != nil {
				return 0, err
			}
			text := Ev("ev.status_remap", St{WF: m.FromWF, Key: m.From, Lab: m.FromLabel}, StOf(to, ts), why)
			if m.From == m.To {
				text = Ev("ev.status_cat", StOf(to, ts), Cat(m.FromCategory), Cat(m.ToCategory), why)
			}
			if err := tx.Emit(ctx, &EntryAppended{Task: r.ID, Author: author, Event: text}); err != nil {
				return 0, err
			}
			if workflow.IsClosed(m.FromCategory) != workflow.IsClosed(ts.Category) {
				if err := tx.Emit(ctx, &BlockerStateChanged{Blocker: r.ID, Closed: workflow.IsClosed(ts.Category), Author: author}); err != nil {
					return 0, err
				}
			}
			if workflow.IsClosed(m.FromCategory) && !workflow.IsClosed(ts.Category) {
				if err := detachFromClosedSprint(ctx, tx, r.ID, author, why); err != nil {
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
func detachFromClosedSprint(ctx context.Context, tx AdminTx, id int64, author string, why i18n.M) error {
	name, found, err := tx.ClosedSprintOf(ctx, id)
	if err != nil || !found {
		return err
	}
	if err := tx.DetachSprint(ctx, id); err != nil {
		return err
	}
	return tx.Emit(ctx, &EntryAppended{Task: id, Author: author, Event: SprintDetached(name, why)})
}

// archivedReopen — правка процесса не должна переоткрыть задачи архивных проектов: они только для
// чтения, а сделанная задача стала бы открытой внутри закрытого спринта.
func archivedReopen(ctx context.Context, wf WorkflowRepo, cur, next *workflow.Workflow, moves []Move) error {
	to := map[string]string{}
	for _, m := range moves {
		to[m.From] = m.To
	}
	var keys, names []string
	for _, st := range cur.Statuses {
		ns := next.Status(st.Key)
		if ns == nil {
			ns = next.Status(to[st.Key])
		}
		if !workflow.IsClosed(st.Category) || ns == nil || workflow.IsClosed(ns.Category) {
			continue
		}
		keys = append(keys, st.Key)
		names = append(names, "«"+st.Label+"»")
	}
	if len(keys) == 0 {
		return nil
	}
	refs, err := wf.ArchivedIn(ctx, cur.ID, keys)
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
		if m.Moves() && m.Count+m.Archived > 0 {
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
			ch = append(ch, Ev("au.wf_status_added", StKey{WF: cur.ID, Key: st.Key}, st.Label, Cat(st.Category)))
			continue
		}
		if old.Label != st.Label {
			ch = append(ch, Ev("au.wf_status_renamed", StKey{WF: cur.ID, Key: st.Key}, old.Label, st.Label))
		}
		if old.Category != st.Category {
			ch = append(ch, Ev("au.wf_status_cat", StKey{WF: cur.ID, Key: st.Key}, Cat(old.Category), Cat(st.Category)))
		}
		if old.Color != st.Color {
			ch = append(ch, Ev("au.wf_status_color", StKey{WF: cur.ID, Key: st.Key}, OptStr(old.Color), OptStr(st.Color)))
		}
		if OptInt(old.WIP) != OptInt(st.WIP) {
			ch = append(ch, Ev("au.wf_status_wip", StKey{WF: cur.ID, Key: st.Key}, OptInt(old.WIP), OptInt(st.WIP)))
		}
		if old.Queue != st.Queue {
			ch = append(ch, Ev("au.wf_status_queue", StKey{WF: cur.ID, Key: st.Key}, yesNo(old.Queue), yesNo(st.Queue)))
		}
	}
	for _, st := range cur.Statuses {
		if !newKeys[st.Key] {
			ch = append(ch, Ev("au.wf_status_removed", StKey{WF: cur.ID, Key: st.Key}, st.Label))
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

// planWorkflow считает план по cur с уже новыми ключами; pending — переименования, которых в базе ещё нет (предпросмотр):
// счётчики карточек читаются по прежним ключам.
func planWorkflow(ctx context.Context, wf WorkflowRepo, cur, next *workflow.Workflow, in *WorkflowInput, pending []StatusRename) (*WorkflowPlan, error) {
	counts, err := wf.StatusCounts(ctx, cur.ID, false)
	if err != nil {
		return nil, err
	}
	counts = rekey(counts, pending)
	archived, err := wf.StatusCounts(ctx, cur.ID, true)
	if err != nil {
		return nil, err
	}
	archived = rekey(archived, pending)
	var removed, recat []workflow.WStatus
	skipped := 0
	for _, st := range cur.Statuses {
		ns := next.Status(st.Key)
		switch {
		case ns == nil:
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
	moves, err := planMoves(cur.ID, removed, counts, archived, next, in.Mapping, func(workflow.WStatus) bool { return true })
	if err != nil {
		return nil, err
	}
	re, err := planMoves(cur.ID, recat, counts, nil, next, nil, func(workflow.WStatus) bool { return false })
	if err != nil {
		return nil, err
	}
	return &WorkflowPlan{Ev: diffWorkflow(cur, in), Moves: append(moves, re...), Skipped: skipped}, nil
}

func planProject(ctx context.Context, wf WorkflowRepo, key string, in *ProjectWorkflowInput) (*WorkflowPlan, [2]*workflow.Workflow, error) {
	var ws [2]*workflow.Workflow
	cur, err := WorkflowOf(ctx, wf, key)
	if err != nil {
		return nil, ws, err
	}
	next, err := LoadWorkflow(ctx, wf, in.WorkflowID)
	if err != nil {
		return nil, ws, err
	}
	ws = [2]*workflow.Workflow{cur, next}
	counts, err := wf.ProjectStatusCounts(ctx, key)
	if err != nil {
		return nil, ws, err
	}
	moves, err := planMoves(cur.ID, cur.Statuses, counts, nil, next, in.Mapping, func(st workflow.WStatus) bool { return next.Status(st.Key) == nil })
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

// Сценарии записи получают репозиторий чтений параметром (repo — над базой, вне транзакции), а внутри
// единицы работы читают и пишут через tx.WorkflowTx(). Права проверяет вызывающий сервис.

// CreateWorkflow — новый процесс: копия существующего (copy_from) или переданный целиком; возвращает его номер.
func CreateWorkflow(ctx context.Context, repo WorkflowRepo, r AdminRepo, in WorkflowInput) (int64, error) {
	if in.CopyFrom != 0 {
		src, err := LoadWorkflow(ctx, repo, in.CopyFrom)
		if err != nil {
			return 0, err
		}
		in.Statuses, in.Transitions = src.Statuses, src.Transitions
		in.Statuses = append([]workflow.WStatus(nil), in.Statuses...)
		for i := range in.Statuses {
			in.Statuses[i].ID = 0
		}
	}
	if err := validateWorkflow(&in); err != nil {
		return 0, err
	}
	var id int64
	err := r.Write(ctx, func(tx AdminTx) error {
		wf := tx.WorkflowTx()
		taken, err := wf.WorkflowNameTaken(ctx, in.Name, 0)
		if err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.workflow_exists", in.Name)
		}
		if id, err = wf.InsertWorkflow(ctx, in.Name); err != nil {
			return err
		}
		if err := wf.WriteStatuses(ctx, id, in.Statuses, in.Transitions); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, WorkflowSubject(id), Ev("au.wf_created", in.Name, describeStatuses(in.Statuses)))
	})
	return id, err
}

// SaveWorkflow — правка процесса целиком. Применение — после резервной копии, одной транзакцией.
func SaveWorkflow(ctx context.Context, repo WorkflowRepo, r AdminRepo, id int64, in WorkflowInput) (*WorkflowPlan, error) {
	p, err := saveWorkflow(ctx, repo, r, id, in)
	return p.Render(i18n.LangOfCtx(ctx)), err
}

func saveWorkflow(ctx context.Context, repo WorkflowRepo, r AdminRepo, id int64, in WorkflowInput) (*WorkflowPlan, error) {
	backlog, err := checkWorkflow(&in)
	if err != nil {
		return nil, err
	}
	// Предпросмотр без статуса backlog отдаёт план: по нему редактор спросит, куда карточки и какой статус
	// примет новые.
	if !backlog && !in.DryRun {
		return nil, i18n.Invalid("err.wf.need_backlog")
	}
	in.Author = AuthorOr(in.Author)
	cur, err := LoadWorkflow(ctx, repo, id)
	if err != nil {
		return nil, err
	}
	if err := checkWorkflowSeen(in.IfSeen, cur); err != nil {
		return nil, err
	}
	ren, err := renamesOf(cur, in.Statuses)
	if err != nil {
		return nil, err
	}
	next := &workflow.Workflow{ID: id, Name: in.Name, Statuses: in.Statuses, Transitions: in.Transitions}
	plan, err := planWorkflow(ctx, repo, withRenames(cur, ren), next, &in, ren)
	if err != nil {
		return nil, err
	}
	plan.Ev = append(renameEvents(id, ren), plan.Ev...)
	plan.NeedBacklog = !backlog
	if in.DryRun {
		return plan, nil
	}
	for _, m := range plan.Moves {
		if m.Required {
			return plan, i18n.Conflict("err.wf.delete_mapping_suggest", m.FromLabel, m.Count+m.Archived, m.To)
		}
	}
	if err := snapshotBefore(ctx, r, plan); err != nil {
		return nil, err
	}
	err = r.Write(ctx, func(tx AdminTx) error {
		wf := tx.WorkflowTx()
		// Перечитываем внутри транзакции: между предпросмотром и записью кто-то мог перевести карточки.
		cur, err := LoadWorkflow(ctx, wf, id)
		if err != nil {
			return err
		}
		if err := checkWorkflowSeen(in.IfSeen, cur); err != nil {
			return err
		}
		ren, err := renamesOf(cur, in.Statuses)
		if err != nil {
			return err
		}
		if len(ren) > 0 {
			if err := wf.RenameStatuses(ctx, id, ren); err != nil {
				return err
			}
			cur = withRenames(cur, ren)
		}
		p, err := planWorkflow(ctx, wf, cur, next, &in, nil)
		if err != nil {
			return err
		}
		p.Ev = append(renameEvents(id, ren), p.Ev...)
		for _, m := range p.Moves {
			if m.Required {
				return i18n.Conflict("err.wf.delete_mapping", m.FromLabel, m.Count+m.Archived)
			}
		}
		if in.NoMoves {
			if err := NoMovesCheck(p.Moves); err != nil {
				return err
			}
		}
		if err := archivedReopen(ctx, wf, cur, next, p.Moves); err != nil {
			return err
		}
		taken, err := wf.WorkflowNameTaken(ctx, in.Name, id)
		if err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.workflow_exists", in.Name)
		}
		// Сначала новые статусы (куда поедут карточки), потом переезд, потом удаление старых.
		if err := wf.UpsertStatuses(ctx, id, in.Statuses); err != nil {
			return err
		}
		moved, err := applyMoves(ctx, tx, wf, p.Moves, next, MoveScope{Workflow: id}, in.Author, Ev("ev.why_wf_edit", in.Name))
		if err != nil {
			return err
		}
		if err := tx.Step("workflow"); err != nil {
			return err
		}
		if err := wf.WriteStatuses(ctx, id, in.Statuses, in.Transitions); err != nil {
			return err
		}
		if err := wf.RenameWorkflow(ctx, id, in.Name); err != nil {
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
		return tx.Audit(ctx, in.Author, WorkflowSubject(id), Ev("au.wf_saved", text, tail))
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// DeleteWorkflow — только неиспользуемый и не процесс по умолчанию.
func DeleteWorkflow(ctx context.Context, r AdminRepo, id int64, author string) error {
	return r.Write(ctx, func(tx AdminTx) error {
		wf := tx.WorkflowTx()
		w, err := LoadWorkflow(ctx, wf, id)
		if err != nil {
			return err
		}
		if w.Default {
			return i18n.Invalid("err.wf.delete_default", w.Name)
		}
		if len(w.Projects) > 0 {
			return i18n.Invalid("err.wf.in_use", w.Name, strings.Join(w.Projects, ", "))
		}
		if err := wf.RemoveWorkflow(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, WorkflowSubject(id), Ev("au.wf_deleted", w.Name))
	})
}

// SetProjectWorkflow переводит проект на другой процесс. Применение — после резервной копии, одной транзакцией.
func SetProjectWorkflow(ctx context.Context, repo WorkflowRepo, r AdminRepo, key string, in ProjectWorkflowInput) (*WorkflowPlan, error) {
	p, err := setProjectWorkflow(ctx, repo, r, key, in)
	return p.Render(i18n.LangOfCtx(ctx)), err
}

func setProjectWorkflow(ctx context.Context, repo WorkflowRepo, r AdminRepo, key string, in ProjectWorkflowInput) (*WorkflowPlan, error) {
	in.Author = AuthorOr(in.Author)
	plan, ws, err := planProject(ctx, repo, key, &in)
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
		wf := tx.WorkflowTx()
		if err := CheckProjectWritable(ctx, tx, key); err != nil {
			return err
		}
		p, ws, err := planProject(ctx, wf, key, &in)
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
		if err := tx.ProjectTx().SetProjectWorkflow(ctx, key, in.WorkflowID); err != nil {
			return err
		}
		if err := tx.RemapStatuses(ctx, key, ws[0].ID, ws[1].ID); err != nil {
			return err
		}
		if err := tx.Step("project"); err != nil {
			return err
		}
		moved, err := applyMoves(ctx, tx, wf, p.Moves, ws[1], MoveScope{Project: key}, in.Author, Ev("ev.why_project_wf", ws[0].Name, ws[1].Name))
		if err != nil {
			return err
		}
		p.Moved, p.Applied, p.Backup = moved, true, plan.Backup
		*plan = *p
		return tx.Audit(ctx, in.Author, ProjectSubject(key), Ev("au.project_wf", ws[0].Name, ws[1].Name, moved))
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// StatusRename — смена ключа статуса: номер, прежний и новый ключ.
type StatusRename struct {
	ID       int64
	From, To string
}

// renamesOf — смены ключей по номерам во входе. Статус без номера идёт по ключу, как раньше: прежний ключ
// уходит, новый добавляется.
func renamesOf(cur *workflow.Workflow, in []workflow.WStatus) ([]StatusRename, error) {
	byID := map[int64]*workflow.WStatus{}
	for i := range cur.Statuses {
		byID[cur.Statuses[i].ID] = &cur.Statuses[i]
	}
	seen := map[int64]bool{}
	moving := map[string]bool{}
	var out []StatusRename
	for _, st := range in {
		if st.ID == 0 {
			continue
		}
		old := byID[st.ID]
		if old == nil || seen[st.ID] {
			return nil, i18n.Invalid("err.wf.status_id", st.ID)
		}
		seen[st.ID] = true
		if old.Key != st.Key {
			out = append(out, StatusRename{ID: st.ID, From: old.Key, To: st.Key})
			moving[old.Key] = true
		}
	}
	for _, r := range out {
		// Ключ, который занимает статус, уходящий без номера: он ещё в базе, и его удаление идёт позже.
		if cur.Status(r.To) != nil && !moving[r.To] {
			return nil, i18n.Invalid("err.wf.rename_taken", r.From, r.To)
		}
	}
	return out, nil
}

// withRenames — процесс с уже переименованными ключами: по нему считается остальной план, а в базе
// переименование к этому моменту либо сделано, либо только предстоит.
func withRenames(cur *workflow.Workflow, ren []StatusRename) *workflow.Workflow {
	if len(ren) == 0 {
		return cur
	}
	to := map[string]string{}
	for _, r := range ren {
		to[r.From] = r.To
	}
	key := func(k string) string {
		if n, ok := to[k]; ok {
			return n
		}
		return k
	}
	c := *cur
	c.Statuses = append([]workflow.WStatus(nil), cur.Statuses...)
	for i := range c.Statuses {
		c.Statuses[i].Key = key(c.Statuses[i].Key)
	}
	c.Transitions = make([]workflow.Transition, len(cur.Transitions))
	for i, t := range cur.Transitions {
		c.Transitions[i] = workflow.Transition{From: key(t.From), To: key(t.To)}
	}
	return &c
}

// rekey — счётчики карточек по прежним ключам, перекладенные на новые.
func rekey(counts map[string]int, ren []StatusRename) map[string]int {
	out := make(map[string]int, len(counts))
	for k, n := range counts {
		out[k] = n
	}
	for _, r := range ren {
		if n, ok := counts[r.From]; ok {
			delete(out, r.From)
			out[r.To] = n
		}
	}
	return out
}

func renameEvents(wf int64, ren []StatusRename) []i18n.M {
	out := make([]i18n.M, len(ren))
	for i, r := range ren {
		out[i] = Ev("au.wf_status_rekeyed", r.From, StKey{WF: wf, Key: r.To})
	}
	return out
}
