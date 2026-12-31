package issue

import (
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// BoardColumn is one saved choice. A status without one follows the default rule of its category.
type BoardColumn struct {
	Status string
	Shown  bool
}

type ColumnSlot struct {
	Status workflow.WStatus
	Pos    int // place in the workflow
	Listed bool
	Shown  bool // for an unlisted status, the default
	Queue  bool // workflow.SprintQueue: the issues of a sprint wait in this backlog status
}

// Done, waiting and active columns are on the board unless something says otherwise; backlog and cancelled are not.
// A queue of sprints is: it is where the sprint starts.
func (s ColumnSlot) ByDefault() bool {
	return s.Queue || s.Status.Category != "backlog" && s.Status.Category != "cancelled"
}

// BoardLayout puts the statuses of a workflow in board order: the saved ones as saved, each other one after
// its predecessor in the workflow. Saved statuses the workflow no longer has are dropped.
func BoardLayout(w *workflow.Workflow, saved []BoardColumn) []ColumnSlot {
	statuses := w.Statuses
	at := map[string]int{}
	for i, st := range statuses {
		at[st.Key] = i
	}
	out := make([]ColumnSlot, 0, len(statuses))
	listed := map[string]bool{}
	for _, c := range saved {
		if i, ok := at[c.Status]; ok && !listed[c.Status] {
			listed[c.Status] = true
			out = append(out, ColumnSlot{Status: statuses[i], Pos: i, Listed: true, Shown: c.Shown, Queue: w.SprintQueue(&statuses[i])})
		}
	}
	prev := -1
	for i, st := range statuses {
		if listed[st.Key] {
			prev = slices.IndexFunc(out, func(s ColumnSlot) bool { return s.Status.Key == st.Key })
			continue
		}
		s := ColumnSlot{Status: st, Pos: i, Queue: w.SprintQueue(&st)}
		s.Shown = s.ByDefault()
		prev++
		out = slices.Insert(out, prev, s)
	}
	return out
}

// Drawn says whether the board has the column. backlog and cancelled are what the board would show of those
// categories without a setting; the archived filter brings back a hidden cancelled column.
func (s ColumnSlot) Drawn(backlog, cancelled bool) bool {
	switch {
	case s.Listed:
		return s.Shown || (s.Status.Category == "cancelled" && cancelled)
	case s.Status.Category == "backlog":
		return backlog
	case s.Status.Category == "cancelled":
		return cancelled
	}
	return true
}

// Hidden says whether the issues of the status are to be counted on a board that has a column setting. A backlog
// status is counted even without a choice of its own: with the side panel gone it would be nowhere. With the
// panel on a board without a sprint the backlog is in sight there. The panel holds only what stands in no open
// sprint: for an issue of one, panel is false.
func (s ColumnSlot) Hidden(backlog, cancelled, panel bool) bool {
	if s.Drawn(backlog, cancelled) {
		return false
	}
	if s.Status.Category == "backlog" {
		return !panel
	}
	return s.Listed
}

// A chosen backlog column replaces the side panel, except on a sprint board: there the column holds the
// sprint and the panel what is left outside it.
func BacklogInColumns(layout []ColumnSlot, sprint bool) bool {
	return !sprint && slices.ContainsFunc(layout, func(s ColumnSlot) bool {
		return s.Listed && s.Shown && s.Status.Category == "backlog"
	})
}

// CheckBoardColumns refuses what the board cannot show. An empty list removes the setting.
func CheckBoardColumns(cols []BoardColumn, statuses []workflow.WStatus) error {
	seen := map[string]bool{}
	shown := 0
	for _, c := range cols {
		if !slices.ContainsFunc(statuses, func(s workflow.WStatus) bool { return s.Key == c.Status }) {
			return i18n.Invalid("err.settings.columns_status", c.Status)
		}
		if seen[c.Status] {
			return i18n.Invalid("err.settings.columns_twice", c.Status)
		}
		seen[c.Status] = true
		if c.Shown {
			shown++
		}
	}
	if len(cols) > 0 && shown == 0 {
		return i18n.Invalid("err.settings.columns_none")
	}
	return nil
}
