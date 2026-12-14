package service

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// счётчики, маркер Blocked, матрица и фильтр по проекту.
func TestStatusReport(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	blocker := store.Mk(t, s, "Блокер", func(n *store.NewTask) { n.Project = "infra" })
	store.Mk(t, s, "Держат", func(n *store.NewTask) { n.Project = "infra"; n.BlockedBy = []int64{blocker} })
	rep, err := New(s).Reports().Status(ctx, "", "")
	if err != nil || rep.Total != 2 {
		t.Fatalf("Status: %+v %v", rep, err)
	}
	var blocked *StatusCounterDTO
	for i := range rep.Counters {
		if rep.Counters[i].Marker {
			blocked = &rep.Counters[i]
		}
	}
	if blocked == nil || blocked.N != 1 || !strings.Contains(blocked.Href, "is%3A+blocked") {
		t.Fatalf("маркер Blocked: %+v", blocked)
	}
	for _, c := range rep.Counters {
		if c.Category == "done" && (c.N7 == nil || c.SP7 == nil) {
			t.Errorf("у done нет «за 7 дней»: %+v", c)
		}
	}
	if len(rep.Lists) != 5 || rep.Lists[3].Key != "blocked" || rep.Lists[3].Total != 1 || rep.Lists[3].Rows[0].Blockers[0] == "" {
		t.Errorf("списки: %+v", rep.Lists)
	}
	if len(rep.Matrix.Rows) != 1 || rep.Matrix.Rows[0].Name != "No epic" || rep.Matrix.Rows[0].Total != 2 {
		t.Errorf("матрица: %+v", rep.Matrix.Rows)
	}
	if only, err := New(s).Reports().Status(ctx, "nope", ""); err != nil || only.Total != 0 {
		t.Errorf("чужой проект: %+v %v", only, err)
	}
}
