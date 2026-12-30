package issue

import (
	"context"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

const (
	ModeSimple = "simple"
	ModeFull   = "full"
)

func normMode(v, def string) (string, error) {
	switch v = strings.TrimSpace(v); v {
	case "":
		return def, nil
	case ModeSimple, ModeFull:
		return v, nil
	}
	return "", i18n.Invalid("err.project.mode", v)
}

// the catalog keys stay literals, for the guard tests
func modeKey(mode string) i18n.K {
	if mode == ModeSimple {
		return i18n.Key("au.mode.simple")
	}
	return i18n.Key("au.mode.full")
}

type ModeInput struct {
	Mode   string
	DryRun bool
	Author string
	// refuse if any card would change its status
	NoMoves bool
	// the caller is not a global administrator, so may not lift the transition rules of a workflow
	KeepRules bool
}

type ModePlan struct {
	Mode    string
	Moves   []Move
	Moved   int
	Applied bool
	Counts  ModeCounts
	// only a global administrator may make this switch
	NeedsAdmin bool
	// the checklist the switch turns on, "" — none
	Checklist string
}

type modeSwitch struct {
	state     ModeState
	cur, next *workflow.Workflow
	moves []Move
	// of them, those applied to a whole status at once
	bulk   []Move
	parked []ParkedCard
	// statuses to add to the private columns before the cards move
	columns []workflow.WStatus
}

// Status keys are never changed. Cards in columns that the full workflow lacks go to the closest status
// by category and are remembered, so that the way back returns those nobody has moved since.
func planMode(ctx context.Context, wf WorkflowRepo, tx ProjectRepo, key, mode string) (*modeSwitch, error) {
	st, found, err := tx.ModeState(ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.project", key)
	}
	s := &modeSwitch{state: st}
	if st.Mode == mode {
		return s, nil
	}
	if s.cur, err = LoadWorkflow(ctx, wf, st.Workflow); err != nil {
		return nil, err
	}
	counts, err := wf.ProjectStatusCounts(ctx, key)
	if err != nil {
		return nil, err
	}
	if mode == ModeFull {
		id := st.Full
		if id == 0 {
			if id, err = wf.DefaultWorkflowID(ctx); err != nil {
				return nil, err
			}
		}
		if s.next, err = LoadWorkflow(ctx, wf, id); err != nil {
			return nil, err
		}
	} else {
		s.next = &workflow.Workflow{Project: key}
		if st.Private != 0 {
			if s.next, err = LoadWorkflow(ctx, wf, st.Private); err != nil {
				return nil, err
			}
		}
		if s.parked, err = tx.ParkedCards(ctx, key); err != nil {
			return nil, err
		}
		kept := s.next
		s.parked = slices.DeleteFunc(s.parked, func(p ParkedCard) bool { return kept.Status(p.Column) == nil })
		// cards on their way back do not make their present status a column
		for _, p := range s.parked {
			counts[p.At]--
		}
		s.columns = simpleColumns(s.next.Statuses, s.cur.Statuses, counts, st.Private == 0)
		s.next.Statuses = s.columns
	}
	// a shared key that is open on one side and closed on the other would reopen or finish the cards
	byCategory := map[string]string{}
	for _, c := range s.cur.Statuses {
		if t := s.next.Status(c.Key); t != nil && workflow.IsClosed(t.Category) != workflow.IsClosed(c.Category) {
			byCategory[c.Key] = s.next.MapByCategory(c)
		}
	}
	if s.moves, err = planMoves(s.cur.ID, s.cur.Statuses, counts, nil, s.next, byCategory, func(workflow.WStatus) bool { return false }); err != nil {
		return nil, err
	}
	s.moves = slices.DeleteFunc(s.moves, func(m Move) bool { return !m.Moves() })
	s.bulk = slices.Clone(s.moves)
	for _, p := range s.parked {
		s.moves = addMove(s.moves, returnMove(s, p))
	}
	return s, nil
}

func returnMove(s *modeSwitch, p ParkedCard) Move {
	from, to := s.next.Status(p.At), s.next.Status(p.Column)
	m := Move{From: p.At, FromLabel: p.At, To: p.Column, ToLabel: to.Label, Count: 1, ToCategory: to.Category, FromWF: s.next.ID}
	if from == nil {
		from = s.cur.Status(p.At)
		m.FromWF = s.cur.ID
	}
	if from != nil {
		m.FromLabel, m.FromCategory = from.Label, from.Category
	}
	return m
}

func addMove(moves []Move, m Move) []Move {
	for i := range moves {
		if moves[i].From == m.From && moves[i].To == m.To {
			moves[i].Count += m.Count
			return moves
		}
	}
	return append(moves, m)
}

// The columns of the simple mode for a project that works by full: the kept ones, or else a copy of
// full's statuses; statuses that hold cards are added, and a shared key takes full's category unless
// that would reopen or finish the column.
func simpleColumns(kept, full []workflow.WStatus, counts map[string]int, fresh bool) []workflow.WStatus {
	out := slices.Clone(kept)
	for _, f := range full {
		i := slices.IndexFunc(out, func(c workflow.WStatus) bool { return c.Key == f.Key })
		switch {
		case i >= 0 && workflow.IsClosed(out[i].Category) == workflow.IsClosed(f.Category):
			out[i].Category, out[i].WaitsOwner, out[i].Queue = f.Category, f.WaitsOwner, f.Queue
		case i >= 0:
		case fresh || counts[f.Key] > 0:
			f.ID, f.WIP = 0, nil
			at := len(out)
			if closed := slices.IndexFunc(out, func(c workflow.WStatus) bool { return workflow.IsClosed(c.Category) }); !fresh && closed >= 0 {
				at = closed
			}
			out = slices.Insert(out, at, f)
		}
	}
	return out
}

// an empty private workflow filled with cols
func newColumns(ctx context.Context, wf WorkflowTx, project string, cols []workflow.WStatus) (int64, error) {
	id, err := wf.InsertPrivateWorkflow(ctx, project)
	if err != nil {
		return 0, err
	}
	return id, wf.WriteStatuses(ctx, id, cols, nil)
}

// SetProjectMode switches a project between the simple and the full mode. Rights are the caller's.
func SetProjectMode(ctx context.Context, r AdminRepo, key string, in ModeInput) (*ModePlan, error) {
	mode, err := normMode(in.Mode, "")
	if err != nil {
		return nil, err
	}
	if mode == "" {
		return nil, i18n.Invalid("err.project.mode", "")
	}
	author := AuthorOr(in.Author)
	plan := &ModePlan{Mode: mode}
	// a dry run writes nothing; the transaction only gives one consistent view
	err = r.Write(ctx, func(atx AdminTx) error {
		wf, tx := atx.WorkflowTx(), atx.ProjectTx()
		s, err := planMode(ctx, wf, tx, key, mode)
		if err != nil {
			return err
		}
		if s.state.Archived {
			return i18n.Invalid("err.project.mode_archived", key)
		}
		if plan.Counts, err = tx.ModeCounts(ctx, key); err != nil {
			return err
		}
		if s.next != nil {
			plan.Moves = s.moves
			plan.Counts.Columns = len(s.next.Statuses)
		}
		// free columns, and back again, would walk around the rules of the full workflow
		plan.NeedsAdmin = mode == ModeSimple && s.next != nil && in.KeepRules && !s.cur.Free()
		if mode == ModeSimple && s.next != nil {
			if plan.Checklist, err = checklistToSwitchOn(ctx, tx, key); err != nil {
				return err
			}
		}
		if in.DryRun || s.next == nil {
			return nil
		}
		if plan.NeedsAdmin {
			return i18n.Forbidden("err.project.mode_restricted", key)
		}
		if in.NoMoves {
			if err := NoMovesCheck(s.moves); err != nil {
				return err
			}
		}
		plan.Moved, err = applyMode(ctx, atx, key, mode, s, author)
		if err != nil {
			return err
		}
		plan.Applied = true
		entry := Ev("au.project_mode", modeKey(mode), plan.Moved)
		if plan.Checklist != "" {
			entry = Join(entry, Ev("au.checklist_settings", key, true, "none"))
		}
		return atx.Audit(ctx, author, ProjectSubject(key), entry)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func applyMode(ctx context.Context, atx AdminTx, key, mode string, s *modeSwitch, author string) (int, error) {
	wf, tx := atx.WorkflowTx(), atx.ProjectTx()
	why := Ev("ev.why_mode", modeKey(mode))
	full := s.cur.ID
	if mode == ModeSimple {
		var err error
		if s.state.Private == 0 {
			s.next.ID, err = newColumns(ctx, wf, key, s.columns)
		} else {
			err = wf.WriteStatuses(ctx, s.next.ID, s.columns, nil)
		}
		if err != nil {
			return 0, err
		}
		if s.next, err = LoadWorkflow(ctx, wf, s.next.ID); err != nil {
			return 0, err
		}
	} else {
		full = 0
		// cards leaving a column the full workflow lacks are remembered before they move
		if err := tx.DropParked(ctx, key); err != nil {
			return 0, err
		}
		for _, m := range s.moves {
			if m.From == m.To {
				continue
			}
			rows, err := wf.MovableTasks(ctx, m.From, MoveScope{Project: key})
			if err != nil {
				return 0, err
			}
			for _, row := range rows {
				if err := tx.ParkCard(ctx, row.ID, m.From, m.To); err != nil {
					return 0, err
				}
			}
		}
	}
	if err := atx.RemapStatuses(ctx, key, s.cur.ID, s.next.ID); err != nil {
		return 0, err
	}
	if err := tx.SetMode(ctx, key, mode, s.next.ID, full); err != nil {
		return 0, err
	}
	// returns are applied card by card below
	moved, err := applyMoves(ctx, atx, wf, s.bulk, s.next, MoveScope{Project: key}, author, why)
	if err != nil {
		return 0, err
	}
	for _, p := range s.parked {
		if err := moveCard(ctx, atx, p.MovableTask, returnMove(s, p), s.next, author, why); err != nil {
			return 0, err
		}
		moved++
	}
	if mode == ModeSimple {
		if err := simpleChecklist(ctx, tx, key); err != nil {
			return 0, err
		}
		return moved, tx.DropParked(ctx, key)
	}
	return moved, nil
}

// The card of a simple project has a checklist, so the "done" list is switched on for a project that
// has no list on and no setting of its own, on or off. Returns the list to switch on, or "".
func checklistToSwitchOn(ctx context.Context, tx ProjectTx, key string) (string, error) {
	views, err := tx.ChecklistViews(ctx, key)
	if err != nil {
		return "", err
	}
	for _, v := range views {
		if v.Enabled || v.Explicit {
			return "", nil
		}
	}
	if _, ok := views["cf_dod"]; !ok {
		return "", nil
	}
	return "cf_dod", nil
}

func simpleChecklist(ctx context.Context, tx ProjectTx, key string) error {
	list, err := checklistToSwitchOn(ctx, tx, key)
	if err != nil || list == "" {
		return err
	}
	return tx.PutChecklist(ctx, list, key, ChecklistCfg{Enabled: true, Mode: "none"})
}
