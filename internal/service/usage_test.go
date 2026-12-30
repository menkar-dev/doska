package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func usageRows(t *testing.T, st *store.Store) map[string]int {
	t.Helper()
	rows, err := st.DB.Query(`SELECT day::text || ' ' || name || ' ' || audience, n FROM usage_counters`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		out[k] = n
	}
	return out
}

// Nothing but a day, a name from the closed list, the audience and a number may be kept.
func TestUsageTableHasOnlyCounters(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := st.DB.Query(`SELECT column_name FROM information_schema.columns
		WHERE table_name = 'usage_counters' AND table_schema = current_schema() ORDER BY column_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
	if want := []string{"audience", "day", "n", "name"}; !slices.Equal(got, want) {
		t.Fatalf("columns of usage_counters: %v, want %v", got, want)
	}
}

func TestUsageService(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	ctx := t.Context()
	s := New(st).Usage()

	if err := s.Load(ctx); err != nil || s.Enabled() {
		t.Fatalf("on by default: %v %v", s.Enabled(), err)
	}
	s.Count("screen.board", issue.UsagePeople, 1)
	if err := s.Flush(ctx); err != nil || len(usageRows(t, st)) != 0 {
		t.Fatalf("written while off: %v %v", usageRows(t, st), err)
	}
	if err := s.Count("project SECRET", issue.UsagePeople, 1); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("an unknown name: %v", err)
	}
	if err := s.Count("screen.board", "anna", 1); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("an unknown audience: %v", err)
	}

	member := WithPrincipal(ctx, &issue.Principal{Name: "anna"})
	for name, call := range map[string]func() error{
		"switch": func() error { return s.SetEnabled(member, true) },
		"report": func() error { _, err := s.Report(member); return err },
		"delete": func() error { return s.DeleteAll(member) },
	} {
		if err := call(); !errors.Is(err, i18n.ErrForbidden) {
			t.Fatalf("%s by a member: %v", name, err)
		}
	}

	if err := s.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	for name, batch := range map[string]map[string]int{
		"a server name": {"use.fold_all": 1, "screen.board": 1},
		"free text":     {"my query": 1},
		"too much":      {"use.fold_all": issue.UsageBatchAmount + 1},
		"not positive":  {"use.fold_all": 0},
	} {
		if err := s.CountBrowser(batch); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := s.CountBrowser(map[string]int{"use.fold_all": 3}); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// a second process adds to the same row
	other := New(st).Usage()
	other.Load(ctx)
	other.Count("use.fold_all", issue.UsagePeople, 2)
	if err := other.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := usageRows(t, st); len(got) != 1 || got["2026-03-10 use.fold_all people"] != 5 {
		t.Fatalf("rows: %v", got)
	}

	// a write that fails keeps the numbers, under the day they were counted
	s.Count("api.read", issue.UsageAgents, 4)
	dead, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Flush(dead); err == nil {
		t.Fatal("want an error")
	}
	now = now.AddDate(0, 0, 1)
	if err := s.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := usageRows(t, st); got["2026-03-10 api.read agents"] != 4 {
		t.Fatalf("after a failure: %v", got)
	}

	// 7 and 30 days
	now = now.AddDate(0, 0, 10)
	s.Count("use.fold_all", issue.UsagePeople, 1)
	rep, err := s.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := rep.Groups[1].Rows[0]
	if first.Name != "use.fold_all" || first.Week != 1 || first.Month != 6 {
		t.Fatalf("report: %+v", first)
	}

	// old days go
	now = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC).AddDate(0, 0, issue.UsageRetentionDays+1)
	s.Tick(ctx)
	got := usageRows(t, st)
	if got["2026-03-10 use.fold_all people"] != 0 || len(got) != 1 {
		t.Fatalf("after pruning: %v", got)
	}

	s.Count("use.fold_all", issue.UsagePeople, 1)
	if err := s.DeleteAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(ctx); err != nil || len(usageRows(t, st)) != 0 {
		t.Fatalf("after delete: %v %v", usageRows(t, st), err)
	}

	// each turn of the switch and the deletion are in the settings log
	log, err := New(st).Audit().Recent(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range log {
		if e.Subject == "usage" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("log entries: %d of %d", n, len(log))
	}

	// switching off drops what is not written yet
	s.Count("use.fold_all", issue.UsagePeople, 1)
	s.SetEnabled(ctx, false)
	s.SetEnabled(ctx, true)
	if err := s.Flush(ctx); err != nil || len(usageRows(t, st)) != 0 {
		t.Fatalf("kept after off: %v %v", usageRows(t, st), err)
	}
}
