package issue

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// UndoWindow is how long a move between sprints and the backlog can be taken back.
const UndoWindow = 10 * time.Minute

// LoggedEvent is an entry of an issue's history as it was written.
type LoggedEvent struct {
	Author, At, Key string
	Args            []any
}

type UndoInput struct {
	IDs []int64 `json:"-"`
	// by issue id: updated_at as the move left it
	IfUpdatedAt map[string]string `json:"if_updated_at"`
	Author      string            `json:"author"`
}

// UndoMove puts back the sprint and the status of every issue, or of none. Where to is read from the history,
// never from the request: otherwise it would be a way round the workflow.
func UndoMove(ctx context.Context, r Repo, in UndoInput) (*BatchOut, error) {
	return RunBatch(ctx, r, Batch{IDs: in.IDs, Perms: []string{PermPlan}, Do: func(ctx context.Context, tx Tx, cur *State) error {
		return undoOne(ctx, tx, cur, in.IfUpdatedAt[strconv.FormatInt(cur.ID, 10)], in.Author)
	}})
}

// written after the move by the same change
var moveNotes = []string{"ev.moved_unmet", "ev.ext_warned", "ev.ext_warned_other", "ev.ext_broke", "ev.ext_broke_other", "ev.ext_off"}

type sprintMove struct {
	from, to             any
	statusFrom, statusTo *St
	steps                int
}

func readMove(e LoggedEvent) (m sprintMove, ok bool) {
	parts := []i18n.M{{Key: e.Key, Args: e.Args}}
	if e.Key == i18n.EvJoinKey {
		parts = parts[:0]
		for _, a := range e.Args {
			p, isM := a.(i18n.M)
			if !isM {
				return m, false
			}
			parts = append(parts, p)
		}
	}
	for i, p := range parts {
		if p.Key != "ev.chg" || len(p.Args) < 4 {
			return m, false
		}
		if i == 0 {
			// an undo is not undone
			note, _ := p.Args[3].(Paren)
			undone := slices.ContainsFunc(note, func(a any) bool { x, ok := a.(i18n.M); return ok && x.Key == "ev.why_undo" })
			if p.Args[0] != any(Fld("Sprint")) || undone {
				return m, false
			}
			m.from, m.to = p.Args[1], p.Args[2]
			continue
		}
		from, a := p.Args[1].(St)
		to, b := p.Args[2].(St)
		if p.Args[0] != any(Fld("State")) || !a || !b {
			return m, false
		}
		if m.statusFrom == nil {
			m.statusFrom = &from
		}
		m.statusTo = &to
		m.steps++
	}
	return m, len(parts) > 0
}

// is cur where the event says the issue went
func (m sprintMove) arrived(cur *State) bool {
	switch x := m.to.(type) {
	case i18n.K:
		if x.Key == "ev.v.next_sprint" {
			return cur.NextSprint
		}
		return x.Key == "ev.v.backlog" && cur.SprintID == nil && !cur.NextSprint
	case string:
		return cur.SprintID != nil && cur.SprintName == x
	}
	return false
}

func undoOne(ctx context.Context, tx Tx, cur *State, seen, author string) error {
	handle := cur.Handle()
	if seen == "" || seen != cur.UpdatedAt {
		return i18n.Conflict("err.undo.changed", handle)
	}
	events, err := tx.RecentEvents(ctx, cur.ID, 20)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(events, func(e LoggedEvent) bool { return !slices.Contains(moveNotes, e.Key) })
	if i < 0 {
		return i18n.Conflict("err.undo.not_move", handle)
	}
	m, ok := readMove(events[i])
	if !ok || !m.arrived(cur) {
		return i18n.Conflict("err.undo.not_move", handle)
	}
	who := tx.Author(author)
	if events[i].Author != who {
		return i18n.Conflict("err.undo.author", handle)
	}
	at, err := time.Parse(time.RFC3339Nano, events[i].At)
	now, nowErr := time.Parse(time.RFC3339Nano, tx.Stamp())
	if err != nil || nowErr != nil || now.Sub(at) > UndoWindow {
		return i18n.Conflict("err.undo.old", handle)
	}
	if cur.ProjectArchived {
		return i18n.Invalid("err.task.archived_project", cur.Project, cur.ID)
	}
	// completing a sprint writes nothing on its finished issues, so the history does not show it
	if cur.SprintState == "closed" {
		return i18n.Conflict("err.undo.completed", handle)
	}
	// reopening tells the blocked issues and lets go of sprints: not something an undo does
	if m.statusFrom != nil && workflow.IsClosed(cur.Category) {
		return i18n.Conflict("err.undo.done", handle)
	}
	next := *cur
	next.SprintID, next.NextSprint, next.SprintName = nil, false, ""
	var back any = i18n.Key("ev.v.backlog")
	// a draft that has become a sprint since is that sprint
	from, filled := m.from, false
	if k, ok := from.(i18n.K); ok && k.Key == "ev.v.next_sprint" {
		id, found, err := tx.FilledSince(ctx, events[i].At)
		if err != nil {
			return err
		}
		if found {
			from, filled = tx.SprintName(ctx, id), true
		}
	}
	switch x := from.(type) {
	case i18n.K:
		if x.Key == "ev.v.next_sprint" {
			next.NextSprint, back = true, i18n.Key("ev.v.next_sprint")
		}
	case string:
		id, _, err := tx.ResolveSprint(ctx, x)
		if err != nil {
			return err
		}
		if id == nil || tx.SprintName(ctx, *id) != x {
			return i18n.Conflict("err.undo.gone", handle)
		}
		next.SprintID, next.SprintName, back = id, x, x
	}
	var left any = i18n.Key("ev.v.backlog")
	if cur.NextSprint {
		left = i18n.Key("ev.v.next_sprint")
	}
	if cur.SprintName != "" {
		left = cur.SprintName
	}
	parts := []i18n.M{Ev("ev.chg", Fld("Sprint"), left, back, Paren{Ev("ev.why_undo")})}
	d := &decision{author: who, cur: cur, next: &next, descEvent: -1}
	if m.statusFrom != nil || filled {
		wf, err := LoadWorkflow(ctx, tx, cur.WorkflowID)
		if err != nil {
			return err
		}
		now := wf.Status(cur.Status)
		st := now
		if m.statusFrom != nil {
			was := statusOf(wf, *m.statusTo)
			st = statusOf(wf, *m.statusFrom)
			if was == nil || was.Key != cur.Status {
				return i18n.Conflict("err.undo.changed", handle)
			}
			if m.statusFrom.WF != wf.ID || st == nil {
				return i18n.Conflict("err.undo.gone", handle)
			}
			// one step is what the sprint itself does to a status, under the right to plan alone
			if m.steps > 1 {
				if err := (&upd{tx: tx, d: d}).may(ctx, PermTransition); err != nil {
					return err
				}
			}
		}
		// the planned sprint the draft became takes nothing that stays in the backlog
		if filled && wf.Project == "" && st != nil && st.Category == "backlog" {
			if to := wf.SprintEnterStatus(st.Key); to != "" {
				st = wf.Status(to)
			}
		}
		if now != nil && st != nil && st.Key != now.Key {
			parts = append(parts, Ev("ev.chg", Fld("State"), StOf(wf, now), StOf(wf, st), Paren(nil)))
			next.Status, next.Category = st.Key, st.Category
			if !workflow.IsClosed(st.Category) {
				next.DoneAt = ""
			}
		}
	}
	d.events = []i18n.M{Join(parts...)}
	return d.write(ctx, tx, cur.ID)
}

// by id, which outlives a rename of the key
func statusOf(wf *workflow.Workflow, s St) *workflow.WStatus {
	for i, x := range wf.Statuses {
		if s.ID != 0 && x.ID == s.ID || s.ID == 0 && x.Key == s.Key {
			return &wf.Statuses[i]
		}
	}
	return nil
}
