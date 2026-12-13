package store

import (
	"context"
	"testing"
	"time"
)

// При равных priority/updated_at/due порядок выдачи — по возрастанию id на обоих бэкендах.
func TestListTiesBreakByID(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	var ids []int64
	for _, title := range []string{"в", "а", "г", "б"} {
		ids = append(ids, Mk(t, s, title, func(n *NewTask) { n.Priority = "P1" }))
	}
	for _, sort := range []string{"", "priority", "updated", "due"} {
		got, err := s.List(ctx, Filter{Sort: sort})
		if err != nil {
			t.Fatal(sort, err)
		}
		if len(got) != len(ids) {
			t.Fatalf("sort=%q: %d задач, ждали %d", sort, len(got), len(ids))
		}
		for i, task := range got {
			if task.ID != ids[i] {
				t.Fatalf("sort=%q: позиция %d — %d, ждали %d", sort, i, task.ID, ids[i])
			}
		}
	}
}
