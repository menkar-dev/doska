package issue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

const BulkMax = 500

// store sets this hook; jql owns the list of parameters.
var BulkNothing = func() error {
	panic("issue.BulkNothing не задан: его ставит store.init (текст — из реестра полей jql)")
}

type BulkFailure struct {
	ID    int64  `json:"id"`
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
	// Standard rules that refused or warned, by name.
	Rules []string `json:"rules,omitempty"`
	Err   error    `json:"-"`
	// The answer is 409 rather than 400: the client reads again and retries.
	Conflict bool `json:"conflict,omitempty"`
	// The answer is 409.
	Warnings []string      `json:"warnings,omitempty"`
	Unmet    []UnmetList   `json:"unmet,omitempty"`
	Refused  []RefusedItem `json:"refused,omitempty"`
	To       string        `json:"to,omitempty"`
	Event    string        `json:"event,omitempty"` // create, status, sprint.enter or sprint.leave
}

func FailureOf(id int64, err error) BulkFailure {
	return BulkFailure{ID: id, Error: err.Error(), Code: i18n.ErrKey(err), Rules: RulesOf(err), Err: err}
}

type BulkError struct{ Failures []BulkFailure }

func (e *BulkError) Error() string { return e.Text(i18n.LangEN) }

func (e *BulkError) Text(lang string) string {
	fs := e.LocalFailures(lang)
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = fmt.Sprintf("#%d: %s", f.ID, f.Error)
	}
	return i18n.Tr(lang, "err.bulk.failed", strings.Join(parts, "; "))
}

func (e *BulkError) Code() string { return "err.bulk.failed" }

func (e *BulkError) LocalFailures(lang string) []BulkFailure {
	out := make([]BulkFailure, len(e.Failures))
	copy(out, e.Failures)
	for i := range out {
		if out[i].Err != nil {
			out[i].Error = i18n.ErrText(lang, out[i].Err)
			var re *RefusedError
			if errors.As(out[i].Err, &re) {
				out[i].Refused, out[i].To, out[i].Event = re.Items(lang), re.To, re.Event
			}
		}
	}
	return out
}

func (e *BulkError) Unwrap() error { return i18n.ErrInvalid }

// errCode checks ErrConflict before ErrInvalid. A warning gives 409 only without a hard refusal,
// or the retry with ack_warnings would answer 400.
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

// "" keeps sprint and fix_version; "backlog" and "none" clear them.
type BulkInput struct {
	IDs          []int64  `json:"-"`
	Status       string   `json:"status"`
	Category     string   `json:"category"`
	Assignee     *string  `json:"assignee"`
	Priority     string   `json:"priority"`
	Sprint       string   `json:"sprint"`      // number, name or active; backlog removes from the sprint
	FixVersion   string   `json:"fix_version"` // number or name; none clears it
	AddLabels    []string `json:"add_labels"`
	RemoveLabels []string `json:"remove_labels"`
	CreateLabels bool     `json:"create_labels"`
	Type         string   `json:"type"`     // task, bug, story, epic or subtask; the rules of PATCH apply
	Estimate     *int     `json:"estimate"` // SP from the scale; 0 clears it
	Parent       FlexRef  `json:"parent"`   // number or key; none, 0 or "-" clears it
	Comment      string   `json:"comment"`
	Author       string   `json:"author"`
	// The same checks in a rolled-back transaction: nothing is written or notified.
	DryRun      bool                       `json:"dry_run"`
	AckWarnings bool                       `json:"ack_warnings"`
	IfUpdatedAt map[string]string          `json:"if_updated_at"`
	Fields      map[string]json.RawMessage `json:"fields"`
}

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

type TaskWarnings struct {
	ID       int64    `json:"id"`
	Warnings []string `json:"warnings"`
}

type SprintDelta struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Before      int     `json:"points_before"`
	After       int     `json:"points_after"`
	TasksBefore int     `json:"tasks_before"`
	TasksAfter  int     `json:"tasks_after"`
	Capacity    *int    `json:"capacity,omitempty"`
	Velocity    float64 `json:"velocity,omitempty"` // over the last three closed sprints
}

type Load struct{ Points, Tasks int }

type SprintHead struct {
	Name, State string
	Capacity    *int
	Velocity    float64
}

type Batch struct {
	IDs      []int64
	Category string // instead of a status
	Ack, Dry bool
	// Its failures are listed with those of the batch.
	Before func(Tx) ([]BulkFailure, error)
	Patch  func(cur *State) Patch
	// empty means edit
	Perms    []string
	Assignee *string
	// Set when a patch changes a status, so the rules will need the git facts.
	Moves bool
	// Do replaces Patch where the change is not an edit.
	Do func(context.Context, Tx, *State) error
}

type BatchOut struct {
	Warnings []TaskWarnings
	Sprints  []SprintDelta
	Preview  []*Task
}

var errDryRun = errors.New("dry run")

// Refusals come in this order: exclusive options, labels, rights on targets, empty edit, then the list.
func Bulk(ctx context.Context, r Repo, in BulkInput) (*BatchOut, error) {
	ctx = Guarded(ctx)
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
		p.Points = &n // 0 clears it; the edit checks the scale
	}
	if v := strings.TrimSpace(string(in.Parent)); v != "" {
		v = strings.TrimSpace(strings.TrimPrefix(v, "#"))
		if v == "0" || v == "-" || strings.EqualFold(v, "none") {
			v = ""
		}
		p.Parent = &v
	}
	for k := range in.IfUpdatedAt {
		if !slices.ContainsFunc(in.IDs, func(id int64) bool { return strconv.FormatInt(id, 10) == k }) {
			return nil, i18n.Invalid("err.bulk.if_updated_at", k)
		}
	}
	if len(in.Fields) > 0 {
		p.Values = in.Fields
	}
	if err := r.CheckTargets(ctx, p, in.IDs...); err != nil {
		return nil, err
	}
	if p.Status == nil && in.Category == "" && p.Assignee == nil && p.Priority == nil && p.Sprint == nil &&
		p.FixVersion == nil && p.Type == nil && p.Points == nil && p.Parent == nil && p.Values == nil && len(add) == 0 && len(remove) == 0 {
		return nil, BulkNothing()
	}
	asked := p
	if in.Category != "" {
		asked.Status = &in.Category // a category is a status change, each issue gets its own status
	}
	b := Batch{IDs: in.IDs, Category: in.Category, Ack: in.AckWarnings, Dry: in.DryRun, Perms: PatchPerms(asked), Assignee: in.Assignee,
		Moves: p.Status != nil || in.Category != "" || p.Sprint != nil}
	// Labels go into the patch of each issue (b.Patch), not into p.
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
		one.IfUpdatedAt = in.IfUpdatedAt[strconv.FormatInt(cur.ID, 10)]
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

// A refusal rolls back only the savepoint of that issue and the others are still checked.
// Any refusal rolls back the whole batch.
func RunBatch(ctx context.Context, r Repo, b Batch) (*BatchOut, error) {
	if len(b.IDs) == 0 {
		return nil, i18n.Invalid("err.bulk.empty_list")
	}
	perms := b.Perms
	if len(perms) == 0 {
		perms = []string{PermEdit}
	}
	ctx = Guarded(ctx)
	if err := r.CheckIDs(claiming(ctx, b.Assignee), perms, b.IDs...); err != nil {
		return nil, err
	}
	if len(b.IDs) > BulkMax {
		return nil, i18n.Invalid("err.bulk.too_many", len(b.IDs), BulkMax)
	}
	if b.Category != "" && !workflow.ValidCategory(b.Category) {
		return nil, i18n.Invalid("err.jql.category", b.Category)
	}
	out := &BatchOut{}
	if b.Moves {
		ctx = prefetchRuleGit(ctx, r, b.IDs...)
	}
	err := r.Write(ctx, func(tx Tx) error {
		if s := tx.Extensions(); s != nil && b.Dry {
			s.Preview()
		}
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
			// Current returns the issue without labels.
			if cur.Tags, err = tx.Tags(ctx, id); err != nil {
				return err
			}
			var one Patch
			if b.Do == nil {
				one = b.Patch(cur)
			}
			if b.Category != "" {
				st, err := statusForCategory(ctx, tx, cur, b.Category)
				if err != nil {
					return err
				}
				one.Status = &st
			}
			var warned []string
			one.AckWarnings = one.AckWarnings || b.Ack
			// spares the rules a second read of the labels
			known := context.WithValue(ctx, knownTagsKey{}, append([]string{}, cur.Tags...))
			apply := func() error { return Apply(known, tx, id, one, &warned) }
			if b.Do != nil {
				apply = func() error { return b.Do(known, tx, cur) }
			}
			if err := apply(); err != nil {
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
			// Read here, because the transaction is rolled back.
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

// If the category cannot be reached, its first status is returned and the edit refuses with the allowed list.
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
