package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

// TrialFacts is the board as a trial of a rule reads it.
type TrialFacts interface {
	RuleFacts
	WorkflowReader
}

type ExtensionTrials interface {
	// ReadTrial runs fn on one snapshot, without the write lock and with nothing that can be written.
	ReadTrial(ctx context.Context, fn func(TrialFacts) error) error
}

// TrialMove is the change to try. From is "" for the status the issue is in.
type TrialMove struct {
	Task          int64
	From, To, Who string
	New           bool // as if the issue were created in To
}

// AskTrial gives fn what the rules are asked about when the issue moves so; they may read only until fn returns. An issue
// out of sight is as one that is not there.
func AskTrial(ctx context.Context, r ExtensionTrials, move TrialMove, fn func(events []*RuleEvent) error) error {
	return r.ReadTrial(ctx, func(tx TrialFacts) error {
		st, err := tx.Current(ctx, move.Task)
		if err != nil {
			return err
		}
		if !CanSee(ctx, st.Project) {
			return i18n.NotFound("err.nf.issue_id", move.Task)
		}
		w, found, err := tx.Workflow(ctx, st.WorkflowID)
		if err != nil {
			return err
		}
		if found && w.Project != "" { // the simple mode: rules sleep
			return i18n.Invalid("err.ext.trial_not_asked")
		}
		if move.From == "" {
			move.From = st.Status
		}
		find := func(key string) (*workflow.WStatus, error) {
			if found {
				if i := slices.IndexFunc(w.Statuses, func(s workflow.WStatus) bool { return s.Key == key }); i >= 0 {
					return &w.Statuses[i], nil
				}
			}
			return nil, i18n.Invalid("err.ext.trial_status", st.Handle(), key)
		}
		to, err := find(move.To)
		if err != nil {
			return err
		}
		var from *workflow.WStatus
		if !move.New {
			if from, err = find(move.From); err != nil {
				return err
			}
		}
		// the board asks nothing about these
		if from != nil && from.Key == to.Key {
			return i18n.Invalid("err.ext.trial_not_asked")
		}
		names := []string{luaapi.EventStatus}
		if move.New {
			names = []string{luaapi.EventCreate}
			if to.Category != "backlog" {
				names = append(names, luaapi.EventStatus)
			}
		}
		reads := &ruleReads{custom: st.Custom}
		events := make([]*RuleEvent, len(names))
		for i, name := range names {
			events[i] = &RuleEvent{Name: name, Task: move.Task, Who: move.Who, By: luaapi.ByPerson, State: st, From: from, To: to, ctx: ctx, tx: tx, reads: reads}
		}
		return fn(events)
	})
}
