package store

import (
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

func TestUsageRepoTwoWriters(t *testing.T) {
	st, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	rows := []issue.UsageRow{
		{Day: "2026-03-10", Name: "screen.board", Audience: issue.UsagePeople, N: 1},
		{Day: "2026-03-10", Name: "api.read", Audience: issue.UsageAgents, N: 2},
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 20 {
				if err := st.UsageRepo().AddUsage(ctx, rows); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	got, err := st.UsageRepo().UsageTotals(ctx, "2026-03-11", "2026-03-01")
	if err != nil || len(got) != 2 {
		t.Fatalf("totals: %v %v", got, err)
	}
	for _, x := range got {
		if want := map[string]int64{"screen.board": 40, "api.read": 80}[x.Name]; x.Month != want || x.Week != 0 {
			t.Fatalf("%s: %+v, want %d in the month and none in the week", x.Name, x, want)
		}
	}
	on, err := st.UsageRepo().UsageEnabled(ctx)
	if err != nil || on {
		t.Fatalf("on by default: %v %v", on, err)
	}
}
