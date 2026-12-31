package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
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

// TrialEvent is what a rule gets when the issue moves so. An issue out of sight is as one that is not there.
func TrialEvent(ctx context.Context, r ExtensionTrials, move TrialMove) (event map[string]any, project string, err error) {
	err = r.ReadTrial(ctx, func(tx TrialFacts) error {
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
		if from != nil && from.Key == to.Key || from == nil && to.Category == "backlog" {
			return i18n.Invalid("err.ext.trial_not_asked")
		}
		project = st.Project
		ask := moveAsk{task: move.Task, who: move.Who, state: st, from: from, to: to}
		event, err = ask.event(ctx, tx)
		return err
	})
	return event, project, err
}
