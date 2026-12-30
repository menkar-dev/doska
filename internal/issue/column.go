package issue

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Columns of a simple project. Rights are the caller's.

// DefaultMaxColumns is the five starting columns and three more.
const DefaultMaxColumns = 8

type ColumnInput struct {
	Label *string
	// empty — active
	Category string
	// 0 — first; nil — keep (a new column goes before the closed ones)
	Position *int
	Author   string
}

func columnEdit(ctx context.Context, r AdminRepo, key string, fn func(atx AdminTx, w *workflow.Workflow) error) (*workflow.Workflow, error) {
	var out *workflow.Workflow
	err := r.Write(ctx, func(atx AdminTx) error {
		wf, tx := atx.WorkflowTx(), atx.ProjectTx()
		st, found, err := tx.ModeState(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.project", key)
		}
		if st.Archived {
			return i18n.Invalid("err.project.mode_archived", key)
		}
		if st.Mode != ModeSimple {
			return i18n.Invalid("err.column.not_simple", key)
		}
		w, err := LoadWorkflow(ctx, wf, st.Workflow)
		if err != nil {
			return err
		}
		if err := fn(atx, w); err != nil {
			return err
		}
		out, err = LoadWorkflow(ctx, wf, st.Workflow)
		return err
	})
	return out, err
}

func columnLabel(w *workflow.Workflow, v, except string) (string, error) {
	v, err := CheckName(i18n.Key("err.w.column_name"), v, 60)
	if err != nil {
		return "", err
	}
	for _, s := range w.Statuses {
		if s.Key != except && strings.EqualFold(s.Label, v) {
			return "", i18n.Conflict("err.column.exists", v)
		}
	}
	return v, nil
}

// the workflow the project returns to from the simple mode
func fullWorkflow(ctx context.Context, atx AdminTx, project string) (*workflow.Workflow, error) {
	wf := atx.WorkflowTx()
	st, _, err := atx.ProjectTx().ModeState(ctx, project)
	if err != nil {
		return nil, err
	}
	if st.Full == 0 {
		if st.Full, err = wf.DefaultWorkflowID(ctx); err != nil {
			return nil, err
		}
	}
	return LoadWorkflow(ctx, wf, st.Full)
}

// A key with a different category in the workflow the project may return to would turn the card
// into something else there, so it is not taken.
func columnKey(label, category string, w, full *workflow.Workflow) string {
	var b strings.Builder
	for _, c := range strings.ToLower(label) {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			b.WriteRune(c)
		case (c == ' ' || c == '-' || c == '_') && b.Len() > 0 && !strings.HasSuffix(b.String(), "_"):
			b.WriteByte('_')
		}
	}
	base := strings.TrimRight(b.String()[:min(b.Len(), 30)], "_")
	switch {
	case base == "":
		base = "column"
	case base[0] < 'a':
		base = "c_" + base
	}
	key := base
	for i := 2; ; i++ {
		other := full.Status(key)
		if w.Status(key) == nil && (other == nil || other.Category == category) {
			return key
		}
		key = base + "_" + strconv.Itoa(i)
	}
}

func AddColumn(ctx context.Context, r AdminRepo, project string, in ColumnInput, limit int) (*workflow.Workflow, error) {
	author := AuthorOr(in.Author)
	return columnEdit(ctx, r, project, func(atx AdminTx, w *workflow.Workflow) error {
		wf := atx.WorkflowTx()
		if len(w.Statuses) >= limit {
			return i18n.Invalid("err.column.too_many", limit)
		}
		raw := ""
		if in.Label != nil {
			raw = *in.Label
		}
		label, err := columnLabel(w, raw, "")
		if err != nil {
			return err
		}
		cat := strings.TrimSpace(in.Category)
		if cat == "" {
			cat = "active"
		}
		if !workflow.ValidCategory(cat) {
			return i18n.Invalid("err.column.category", cat)
		}
		full, err := fullWorkflow(ctx, atx, project)
		if err != nil {
			return err
		}
		pos := slices.IndexFunc(w.Statuses, func(s workflow.WStatus) bool { return workflow.IsClosed(s.Category) })
		if pos < 0 {
			pos = len(w.Statuses)
		}
		if in.Position != nil {
			pos = max(0, min(*in.Position, len(w.Statuses)))
		}
		col := workflow.WStatus{Key: columnKey(label, cat, w, full), Label: label, Color: workflow.CategoryColor(cat), Category: cat}
		if err := wf.WriteStatuses(ctx, w.ID, slices.Insert(slices.Clone(w.Statuses), pos, col), nil); err != nil {
			return err
		}
		return atx.Audit(ctx, author, ProjectSubject(project), Ev("au.column_added", project, label))
	})
}

// UpdateColumn renames, moves a column or changes its category; its key stays.
func UpdateColumn(ctx context.Context, r AdminRepo, project, key string, in ColumnInput) (*workflow.Workflow, error) {
	author := AuthorOr(in.Author)
	return columnEdit(ctx, r, project, func(atx AdminTx, w *workflow.Workflow) error {
		i := slices.IndexFunc(w.Statuses, func(s workflow.WStatus) bool { return s.Key == key })
		if i < 0 {
			return i18n.NotFound("err.nf.column", key)
		}
		next := slices.Clone(w.Statuses)
		col := next[i]
		var changes []i18n.M
		if in.Label != nil {
			label, err := columnLabel(w, *in.Label, key)
			if err != nil {
				return err
			}
			if label != col.Label {
				changes = append(changes, Ev("au.column_renamed", project, col.Label, label))
				col.Label = label
			}
		}
		pos := i
		if in.Position != nil {
			pos = max(0, min(*in.Position, len(next)-1))
		}
		if pos != i {
			changes = append(changes, Ev("au.column_moved", project, col.Label, pos+1))
		}
		var moves []Move
		if cat := strings.TrimSpace(in.Category); cat != "" && cat != col.Category {
			if !workflow.ValidCategory(cat) {
				return i18n.Invalid("err.column.category", cat)
			}
			if workflow.IsClosed(cat) && !slices.ContainsFunc(next, func(s workflow.WStatus) bool { return s.Key != key && !workflow.IsClosed(s.Category) }) {
				return i18n.Invalid("err.column.last", col.Label)
			}
			counts, err := atx.WorkflowTx().ProjectStatusCounts(ctx, project)
			if err != nil {
				return err
			}
			if n := counts[key]; n > 0 {
				moves = []Move{{From: key, FromLabel: col.Label, To: key, ToLabel: col.Label, Count: n,
					FromCategory: col.Category, ToCategory: cat, FromWF: w.ID}}
			}
			changes = append(changes, Ev("au.column_category", project, col.Label, Cat(cat)))
			if col.Color == workflow.CategoryColor(col.Category) {
				col.Color = workflow.CategoryColor(cat)
			}
			col.Category = cat
			col.WaitsOwner = col.WaitsOwner && cat == "waiting"
			col.Queue = col.Queue && cat == "active"
			// a column that gets back the category the full workflow has for it gets its flags back too
			full, err := fullWorkflow(ctx, atx, project)
			if err != nil {
				return err
			}
			if f := full.Status(key); f != nil && f.Category == cat {
				col.WaitsOwner, col.Queue = f.WaitsOwner, f.Queue
			}
		}
		if len(changes) == 0 {
			return nil
		}
		if len(moves) > 0 {
			to := *w
			to.Statuses = slices.Clone(next)
			to.Statuses[i] = col
			if _, err := applyMoves(ctx, atx, atx.WorkflowTx(), moves, &to, MoveScope{Project: project}, author, Ev("ev.why_column_category", col.Label)); err != nil {
				return err
			}
		}
		next = slices.Insert(slices.Delete(next, i, i+1), pos, col)
		if err := atx.WorkflowTx().WriteStatuses(ctx, w.ID, next, nil); err != nil {
			return err
		}
		return atx.Audit(ctx, author, ProjectSubject(project), Join(changes...))
	})
}

// RemoveColumn deletes a column; its cards go to the column to, which is required if it has any.
func RemoveColumn(ctx context.Context, r AdminRepo, project, key, to, author string) (*workflow.Workflow, error) {
	author = AuthorOr(author)
	return columnEdit(ctx, r, project, func(atx AdminTx, w *workflow.Workflow) error {
		wf := atx.WorkflowTx()
		col := w.Status(key)
		if col == nil {
			return i18n.NotFound("err.nf.column", key)
		}
		left := slices.DeleteFunc(slices.Clone(w.Statuses), func(s workflow.WStatus) bool { return s.Key == key })
		if !slices.ContainsFunc(left, func(s workflow.WStatus) bool { return !workflow.IsClosed(s.Category) }) {
			return i18n.Invalid("err.column.last", col.Label)
		}
		counts, err := wf.ProjectStatusCounts(ctx, project)
		if err != nil {
			return err
		}
		moved := 0
		if n := counts[key]; n > 0 {
			if to == "" {
				return i18n.Conflict("err.column.need_target", col.Label, n)
			}
			target := w.Status(to)
			if target == nil || to == key {
				return i18n.NotFound("err.nf.column", to)
			}
			m := Move{From: key, FromLabel: col.Label, To: to, ToLabel: target.Label, Count: n,
				FromCategory: col.Category, ToCategory: target.Category, FromWF: w.ID}
			moved, err = applyMoves(ctx, atx, wf, []Move{m}, w, MoveScope{Project: project}, author, Ev("ev.why_column", col.Label))
			if err != nil {
				return err
			}
		}
		if err := wf.WriteStatuses(ctx, w.ID, left, nil); err != nil {
			return err
		}
		return atx.Audit(ctx, author, ProjectSubject(project), Ev("au.column_removed", project, col.Label, moved))
	})
}
