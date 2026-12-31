package service

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/store"
)

func TestExtensionReportDoesNotUndoAnAdministrator(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	s := New(st).Extensions()
	add := func(version string) (seq int64) {
		store.Must(t, s.units.Write(ctx, func(tx issue.ExtensionTx) (err error) {
			seq, err = tx.AddExtensionVersion(ctx, issue.ExtensionVersion{Extension: "gate", Version: version, Name: "Gate",
				Package: []byte("x"), InstalledAt: s.stamp(), InstalledBy: "owner"})
			return err
		}))
		return seq
	}
	state := func() (disabled string, fails int) {
		store.Must(t, st.DB.QueryRow(`SELECT disabled, fails FROM extensions`).Scan(&disabled, &fails))
		return disabled, fails
	}
	report := func(version int64) {
		s.persist(ctx, issue.RuleReport{States: map[string]issue.RuleState{"gate": {Version: version, Fails: 5, TurnedOff: true}}})
	}
	first := add("1.0.0")
	second := add("1.1.0")
	report(first) // the write that ran the former code ends after the update
	if d, n := state(); d != "" || n != 0 {
		t.Errorf("an old version counted against the new one: %q %d", d, n)
	}
	store.Must(t, s.units.Write(ctx, func(tx issue.ExtensionTx) error { return tx.SetExtensionState(ctx, "gate", issue.ExtOff, 0) }))
	report(second) // and one that ends after an administrator has turned it off
	if d, _ := state(); d != issue.ExtOff {
		t.Errorf("turned off by an administrator, now %q", d)
	}
}

func TestPackageThatDoesNotLoadStaysABrokenRule(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	_, err = st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"})
	store.Must(t, err)
	s := New(st).Extensions()
	store.Must(t, s.units.Write(ctx, func(tx issue.ExtensionTx) error {
		if _, err := tx.AddExtensionVersion(ctx, issue.ExtensionVersion{Extension: "gate", Version: "1", Name: "Gate",
			Package: []byte("not a package any more"), InstalledAt: s.stamp(), InstalledBy: "owner"}); err != nil {
			return err
		}
		return tx.SetExtensionUse(ctx, "gate", "infra", true, true)
	}))
	store.Must(t, s.Load(ctx))
	run := s.Rules().Begin()
	if run == nil || !run.Wants("infra") {
		t.Fatal("the rule is gone from a strict project")
	}
	got, err := issue.Ask(ctx, nil, run, issue.Change{Event: luaapi.EventStatus, State: &issue.State{Project: "infra"}})
	store.Must(t, err)
	if len(got) != 1 || got[0].Kind != issue.RuleBroken || !got[0].Strict {
		t.Errorf("%+v", got)
	}
}
