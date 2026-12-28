package issue

import (
	"context"
	"time"
)

func SettleLaunch(ctx context.Context, units UserUnits, now time.Time) (restored bool, err error) {
	at := stampOf(now)
	err = units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		known, same, err := rt.AtHome(ctx)
		if err != nil || same {
			return err
		}
		if !known {
			return rt.SetHome(ctx, "")
		}
		restored = true
		runs, err := rt.UnfinishedRuns(ctx)
		if err != nil {
			return err
		}
		for _, r := range runs {
			i, _, err := rt.RunIssueOf(ctx, r.Task)
			if err != nil {
				return err
			}
			if _, err := rt.EndRun(ctx, r.ID, r.State, RunStopped, RunNoteRestored, "", at); err != nil {
				return err
			}
			if r.Held() {
				if err := returnName(ctx, u.AgentTx(), r.Agent, i.Key); err != nil {
					return err
				}
			}
		}
		runners, err := rt.Runners(ctx)
		if err != nil {
			return err
		}
		for _, r := range runners {
			if err := rt.RevokeRunner(ctx, r.ID, at); err != nil {
				return err
			}
		}
		if err := rt.ClearLaunchers(ctx); err != nil {
			return err
		}
		if err := rt.SetHome(ctx, at); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "launch", Ev("au.launch_restored", len(runs), len(runners)))
	})
	return restored, err
}

func MarkRestored(ctx context.Context, units UserUnits) error {
	return units.Write(ctx, func(u UserUnit) error { return u.RunTx().MarkCopy(ctx) })
}
