package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
)

// RuleReport is what one write leaves to be stored about the rules it asked.
type RuleReport struct {
	Failures []ExtensionFailure
	// States of the extensions whose count of errors changed.
	States map[string]RuleState
}

type RuleState struct {
	Version   int64 // the code that was run; a newer one owes nothing for it
	Fails     int
	TurnedOff bool
}

// RuleReportIn is a report with what was read before the write lock.
type RuleReportIn struct {
	RuleReport
	Extensions []*ExtensionRow
	// Earlier failures of those turned off, newest first.
	Earlier map[string][]ExtensionFailure
	Author  string
	Stamp   func() string
	Limit   int // errors in a row that turn off
}

// StoreRuleReport writes the errors and their count, turns off what has earned it and tells the administrators. It
// never writes back what it did not decide: an administrator may have turned an extension off or updated it meanwhile.
func StoreRuleReport(ctx context.Context, units ExtensionUnits, in RuleReportIn) error {
	return units.Write(ctx, func(tx ExtensionTx) error {
		author := in.Author
		if author == "" {
			author = "doska" // the shared token writes without a name, the log wants one
		}
		for _, f := range in.Failures {
			f.At = in.Stamp()
			if err := tx.AddExtensionError(ctx, f); err != nil {
				return err
			}
		}
		for _, e := range in.Extensions {
			st, ok := in.States[e.ID]
			if !ok {
				continue
			}
			if err := tx.CountExtensionErrors(ctx, e.ID, st.Version, st.Fails); err != nil {
				return err
			}
			if !st.TurnedOff {
				continue
			}
			off, err := tx.TurnOffExtension(ctx, e.ID, st.Version)
			if err != nil {
				return err
			}
			if !off {
				continue
			}
			if err := tx.Audit(ctx, author, "extension:"+e.ID, Ev("au.ext_turned_off", e.Name, in.Limit)); err != nil {
				return err
			}
			if err := noteTurnedOff(ctx, tx, author, Ev("ev.ext_off", e.Name, in.Limit), e.ID, in); err != nil {
				return err
			}
		}
		return nil
	})
}

// The note goes into the issue of the last error that still has one: a notification cannot be without an issue.
func noteTurnedOff(ctx context.Context, tx ExtensionTx, author string, note i18n.M, id string, in RuleReportIn) error {
	var candidates []int64
	for _, f := range slices.Backward(in.Failures) {
		if f.Extension == id {
			candidates = append(candidates, f.Task)
		}
	}
	for _, f := range in.Earlier[id] {
		candidates = append(candidates, f.Task)
	}
	for _, task := range candidates {
		if task == 0 {
			continue
		}
		// the issue may have gone with the write that was rolled back
		_, found, err := tx.Tasks().SprintOf(ctx, task)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		entry := &EntryAppended{Task: task, Author: author, Event: note}
		if err := tx.Emit(ctx, entry); err != nil {
			return err
		}
		return tx.NotifyAdmins(ctx, task, entry.ID)
	}
	return nil
}
