package issue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// BulkMax — потолок пакета: больше задач за один запрос не берём.
const BulkMax = 500

// BulkNothing — текст отказа «не задано ни одного изменения»: перечень параметров живёт в реестре полей (jql), хук ставит store.
var BulkNothing = func() error {
	panic("issue.BulkNothing не задан: его ставит store.init (текст — из реестра полей jql)")
}

// BulkFailure — почему не прошла одна задача пакета.
type BulkFailure struct {
	ID    int64  `json:"id"`
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
	// Err — исходная ошибка: ответ собирает по ней текст на языке запроса.
	Err error `json:"-"`
	// Conflict — задачу изменили после if_updated_at: клиент перечитывает и
	// повторяет, а не правит запрос (ответ — 409, а не 400).
	Conflict bool `json:"conflict,omitempty"`
	// Warnings — режим warn без ack_warnings: задача пошла бы с неотмеченными пунктами (ответ — 409).
	Warnings []string    `json:"warnings,omitempty"`
	Unmet    []UnmetList `json:"unmet,omitempty"`
}

// FailureOf — отказ одной задачи пакета: текст по-английски для логов, ошибка и код — для ответа.
func FailureOf(id int64, err error) BulkFailure {
	return BulkFailure{ID: id, Error: err.Error(), Code: i18n.ErrKey(err), Err: err}
}

// BulkError — пакет не применён целиком; Failures — все задачи, которые не прошли.
type BulkError struct{ Failures []BulkFailure }

func (e *BulkError) Error() string { return e.Text(i18n.LangEN) }

// Text — сводка отказов на языке запроса.
func (e *BulkError) Text(lang string) string {
	fs := e.LocalFailures(lang)
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = fmt.Sprintf("#%d: %s", f.ID, f.Error)
	}
	return i18n.Tr(lang, "err.bulk.failed", strings.Join(parts, "; "))
}

func (e *BulkError) Code() string { return "err.bulk.failed" }

// LocalFailures — копия отказов с текстами на языке запроса.
func (e *BulkError) LocalFailures(lang string) []BulkFailure {
	out := make([]BulkFailure, len(e.Failures))
	copy(out, e.Failures)
	for i := range out {
		if out[i].Err != nil {
			out[i].Error = i18n.ErrText(lang, out[i].Err)
		}
	}
	return out
}

func (e *BulkError) Unwrap() error { return i18n.ErrInvalid }

// Is — пакет с отказом-конфликтом отвечает 409: errCode проверяет ErrConflict раньше ErrInvalid.
// Мягкие отказы (warn) дают 409 только когда жёстких нет: иначе повтор с ack_warnings ответил бы 400.
func (e *BulkError) Is(target error) bool {
	if target != i18n.ErrConflict {
		return false
	}
	soft, hard := false, false
	for _, f := range e.Failures {
		switch {
		case f.Conflict:
			return true
		case len(f.Warnings) > 0:
			soft = true
		default:
			hard = true
		}
	}
	return soft && !hard
}

// BulkInput — массовая правка полей. Пустое поле не трогается; sprint и
// fix_version "" не годятся (это «не менять») — снять: "backlog" / "none".
type BulkInput struct {
	IDs          []int64  `json:"-"`
	Status       string   `json:"status"`
	Category     string   `json:"category"`
	Assignee     *string  `json:"assignee"` // "" — снять исполнителя
	Priority     string   `json:"priority"`
	Sprint       string   `json:"sprint"`      // номер, имя, active; backlog — убрать из спринта
	FixVersion   string   `json:"fix_version"` // номер, имя; none — снять
	AddLabels    []string `json:"add_labels"`
	RemoveLabels []string `json:"remove_labels"`
	CreateLabels bool     `json:"create_labels"`
	Type         string   `json:"type"`     // task, bug, story, epic, subtask — правила смены типа те же, что у PATCH
	Estimate     *int     `json:"estimate"` // SP из шкалы; 0 — снять оценку
	Parent       FlexRef  `json:"parent"`   // номер или ключ родителя; none, 0 или "-" — снять
	Comment      string   `json:"comment"`
	Author       string   `json:"author"`
	// DryRun — те же проверки в транзакции, которая откатывается: без записи,
	// истории, аудита и уведомлений. Ответ — задачи «после» и итоги спринтов.
	DryRun      bool `json:"dry_run"`
	AckWarnings bool `json:"ack_warnings"`
}

// FlexRef — ссылка на задачу, которую присылают числом или строкой: 12, "12", "TSK-12".
type FlexRef string

func (r *FlexRef) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*r = FlexRef(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return i18n.Invalid("err.task.parent")
	}
	*r = FlexRef(n.String())
	return nil
}

// TaskWarnings — принятые предупреждения режима warn по одной задаче.
type TaskWarnings struct {
	ID       int64    `json:"id"`
	Warnings []string `json:"warnings"`
}

// SprintDelta — спринт, чей состав изменился: SP до и после, ёмкость, velocity.
type SprintDelta struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Before      int     `json:"points_before"`
	After       int     `json:"points_after"`
	TasksBefore int     `json:"tasks_before"`
	TasksAfter  int     `json:"tasks_after"`
	Capacity    *int    `json:"capacity,omitempty"`
	Velocity    float64 `json:"velocity,omitempty"` // среднее «сделано» трёх последних закрытых спринтов проекта
}

// Load — объём незакрытого спринта: SP и число задач.
type Load struct{ Points, Tasks int }

// SprintHead — шапка спринта для итога пакета.
type SprintHead struct {
	Name, State string
	Capacity    *int
	Velocity    float64
}

// Batch — пакет: одна правка на каждую задачу списка в одной единице работы, точка сохранения на задачу.
type Batch struct {
	IDs      []int64
	Category string // вместо статуса: первая достижимая категория
	Ack, Dry bool
	// Before — проверка до задач (метки, «вынуть можно только своё»): отказы списком идут в пакет.
	Before func(Tx) ([]BulkFailure, error)
	// Patch — правка для задачи по её текущему состоянию.
	Patch func(cur *State) Patch
	// Perms — права, нужные на каждую задачу пакета; пусто — edit.
	Perms []string
}

// BatchOut — итог пакета без задач: Preview — задачи «после» пробного прогона.
type BatchOut struct {
	Warnings []TaskWarnings
	Sprints  []SprintDelta
	Preview  []*Task
}

// errDryRun — откат пробного прогона: единица работы откатывает всё, что сделала.
var errDryRun = errors.New("dry run")

// Bulk разбирает массовую правку и гонит её через пакет. Порядок отказов: взаимоисключение, метки,
// права на цели, пустая правка, затем проверки списка.
func Bulk(ctx context.Context, r Repo, in BulkInput) (*BatchOut, error) {
	if in.Status != "" && in.Category != "" {
		return nil, i18n.Invalid("err.bulk.status_or_category")
	}
	add, remove := NormTags(in.AddLabels), NormTags(in.RemoveLabels)
	for _, a := range add {
		for _, rm := range remove {
			if a == rm {
				return nil, i18n.Invalid("err.bulk.label_both", a)
			}
		}
	}
	p := Patch{Author: in.Author, Comment: strings.TrimSpace(in.Comment), CreateLabels: in.CreateLabels}
	if in.Status != "" {
		p.Status = &in.Status
	}
	if in.Assignee != nil {
		p.Assignee = in.Assignee
	}
	if v := strings.TrimSpace(in.Priority); v != "" {
		p.Priority = &v
	}
	if v := strings.TrimSpace(in.Sprint); v != "" {
		if strings.EqualFold(v, "backlog") || strings.EqualFold(v, "none") || v == "-" {
			v = ""
		}
		p.Sprint = &v
	}
	if v := strings.TrimSpace(in.FixVersion); v != "" {
		if v == "-" {
			v = "none"
		}
		p.FixVersion = &v
	}
	if v := strings.TrimSpace(in.Type); v != "" {
		p.Type = &v
	}
	if in.Estimate != nil {
		n := *in.Estimate
		p.Points = &n // 0 — снять; шкалу проверяет правка
	}
	if v := strings.TrimSpace(string(in.Parent)); v != "" {
		v = strings.TrimSpace(strings.TrimPrefix(v, "#"))
		if v == "0" || v == "-" || strings.EqualFold(v, "none") {
			v = ""
		}
		p.Parent = &v
	}
	if err := r.CheckTargets(ctx, p); err != nil {
		return nil, err
	}
	if p.Status == nil && in.Category == "" && p.Assignee == nil && p.Priority == nil && p.Sprint == nil &&
		p.FixVersion == nil && p.Type == nil && p.Points == nil && p.Parent == nil && len(add) == 0 && len(remove) == 0 {
		return nil, BulkNothing()
	}
	asked := p
	if in.Category != "" {
		asked.Status = &in.Category // категория — та же смена статуса, сам статус у каждой задачи свой
	}
	b := Batch{IDs: in.IDs, Category: in.Category, Ack: in.AckWarnings, Dry: in.DryRun, Perms: PatchPerms(asked)}
	// Метки ложатся в правку задачи по одной (b.Patch), в p их нет.
	if (len(add) > 0 || len(remove) > 0) && !slices.Contains(b.Perms, PermEdit) {
		b.Perms = append(b.Perms, PermEdit)
	}
	if len(add) > 0 {
		b.Before = func(tx Tx) ([]BulkFailure, error) {
			return nil, tx.EnsureLabels(ctx, add, in.CreateLabels, in.Author)
		}
	}
	b.Patch = func(cur *State) Patch {
		one := p
		if len(add) > 0 || len(remove) > 0 {
			drop := map[string]bool{}
			for _, t := range remove {
				drop[t] = true
			}
			tags := []string{}
			for _, t := range NormTags(append(append([]string{}, cur.Tags...), add...)) {
				if !drop[t] {
					tags = append(tags, t)
				}
			}
			one.Tags = &tags
		}
		return one
	}
	return RunBatch(ctx, r, b)
}

// RunBatch — проход пакета: список, права, потолок, категория, затем задачи по одной в точке сохранения:
// отказ одной откатывает только её, и проверка остальных продолжается; есть отказы — откат всего пакета.
func RunBatch(ctx context.Context, r Repo, b Batch) (*BatchOut, error) {
	if len(b.IDs) == 0 {
		return nil, i18n.Invalid("err.bulk.empty_list")
	}
	perms := b.Perms
	if len(perms) == 0 {
		perms = []string{PermEdit}
	}
	if err := r.CheckIDs(ctx, perms, b.IDs...); err != nil {
		return nil, err
	}
	if len(b.IDs) > BulkMax {
		return nil, i18n.Invalid("err.bulk.too_many", len(b.IDs), BulkMax)
	}
	if b.Category != "" && !workflow.ValidCategory(b.Category) {
		return nil, i18n.Invalid("err.jql.category", b.Category)
	}
	out := &BatchOut{}
	err := r.Write(ctx, func(tx Tx) error {
		if b.Before != nil {
			fails, err := b.Before(tx)
			if err != nil {
				return err
			}
			if len(fails) > 0 {
				return &BulkError{Failures: fails}
			}
		}
		before, err := tx.SprintLoads(ctx)
		if err != nil {
			return err
		}
		var fails []BulkFailure
		seen := map[int64]bool{}
		for _, id := range b.IDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			if err := tx.Savepoint(ctx); err != nil {
				return err
			}
			cur, err := tx.Current(ctx, id)
			if errors.Is(err, i18n.ErrNotFound) {
				fails = append(fails, FailureOf(id, err))
				if err := tx.ReleaseSavepoint(ctx); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			// Current отдаёт задачу без меток: пакету нужен их текущий набор из этой же транзакции.
			if cur.Tags, err = tx.Tags(ctx, id); err != nil {
				return err
			}
			one := b.Patch(cur)
			if b.Category != "" {
				st, err := statusForCategory(ctx, tx, cur, b.Category)
				if err != nil {
					return err
				}
				one.Status = &st
			}
			var warned []string
			one.AckWarnings = one.AckWarnings || b.Ack
			if err := Apply(ctx, tx, id, one, &warned); err != nil {
				if !errors.Is(err, i18n.ErrInvalid) && !errors.Is(err, i18n.ErrNotFound) && !errors.Is(err, i18n.ErrConflict) {
					return err
				}
				w := WarnsOf(err)
				f := FailureOf(id, err)
				f.Conflict, f.Warnings, f.Unmet = errors.Is(err, i18n.ErrConflict) && w == nil, w, UnmetOf(err)
				fails = append(fails, f)
				if err := tx.RollbackToSavepoint(ctx); err != nil {
					return err
				}
			} else if len(warned) > 0 {
				out.Warnings = append(out.Warnings, TaskWarnings{ID: id, Warnings: warned})
			}
			if err := tx.ReleaseSavepoint(ctx); err != nil {
				return err
			}
		}
		if len(fails) > 0 {
			return &BulkError{Failures: fails}
		}
		if out.Sprints, err = sprintDeltas(ctx, tx, before); err != nil {
			return err
		}
		if b.Dry {
			var uniq []int64
			seen := map[int64]bool{}
			for _, id := range b.IDs {
				if !seen[id] {
					seen[id] = true
					uniq = append(uniq, id)
				}
			}
			// Задачи «после» — из этой же транзакции: она откатится.
			if out.Preview, err = tx.Preview(ctx, uniq); err != nil {
				return err
			}
			return errDryRun
		}
		return nil
	})
	if b.Dry && errors.Is(err, errDryRun) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// sprintDeltas — спринты, чей состав изменился после правки, с ёмкостью и velocity.
func sprintDeltas(ctx context.Context, tx Tx, before map[int64]Load) ([]SprintDelta, error) {
	after, err := tx.SprintLoads(ctx)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for id, v := range after {
		if before[id] != v {
			ids[id] = true
		}
	}
	for id, v := range before {
		if after[id] != v {
			ids[id] = true
		}
	}
	var out []SprintDelta
	for id := range ids {
		h, err := tx.SprintHead(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, SprintDelta{ID: id, Name: h.Name, State: h.State, Before: before[id].Points, After: after[id].Points,
			TasksBefore: before[id].Tasks, TasksAfter: after[id].Tasks, Capacity: h.Capacity, Velocity: h.Velocity})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// statusForCategory — первый статус категории, куда задачу можно перевести из текущего (или текущий,
// если он уже этой категории); если из текущего туда не дойти — первый статус категории: правка откажет
// с перечнем разрешённого.
func statusForCategory(ctx context.Context, tx Tx, cur *State, cat string) (string, error) {
	if cur.Category == cat {
		return cur.Status, nil
	}
	w, err := LoadWorkflow(ctx, tx, cur.WorkflowID)
	if err != nil {
		return "", err
	}
	for _, st := range w.AllowedFrom(cur.Status) {
		if st.Category == cat {
			return st.Key, nil
		}
	}
	if first := w.FirstOf(cat); first != nil {
		return first.Key, nil
	}
	return "—", nil
}
