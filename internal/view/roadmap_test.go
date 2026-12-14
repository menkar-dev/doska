package view

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestRoadmapDerivesDates(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	s.Now = func() time.Time { return time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC) }
	epic := func(title string, opts ...func(*store.NewTask)) int64 {
		return store.Mk(t, s, title, append([]func(*store.NewTask){func(n *store.NewTask) { n.Project = "infra"; n.Type = "epic" }}, opts...)...)
	}
	own := epic("свои даты", func(n *store.NewTask) { n.Start = "2026-05-01"; n.Due = "2026-05-15" })
	kids := epic("по подзадачам")
	for i, d := range [][2]string{{"2026-05-10", "2026-06-01"}, {"2026-05-05", "2026-06-20"}} {
		c := store.Mk(t, s, "под", func(n *store.NewTask) { n.Project = "infra"; n.Parent = kids; n.Start = d[0]; n.Due = d[1] })
		if i == 0 {
			store.SetStatus(t, s, c, "done")
		}
	}
	v := store.MkVersion(t, s, "infra", "1.0", "2026-07-01")
	byVer := epic("по версии", func(n *store.NewTask) { n.FixVersion = v.Name })
	open := epic("без срока")
	gone := epic("отменён")
	store.SetStatus(t, s, gone, "cancelled")

	rm, err := RoadmapOf(ctx, s, service.New(s), "infra", false)
	store.Must(t, err)
	got := map[int64]*RoadmapItem{}
	for _, it := range rm.Items {
		got[it.Epic.ID] = it
	}
	if _, ok := got[gone]; ok || len(rm.Items) != 4 {
		t.Fatalf("отменённый на роадмапе или не все: %d", len(rm.Items))
	}
	if it := got[own]; it.Start != "2026-05-01" || it.End != "2026-05-15" || it.StartFrom != "start_date" || it.EndFrom != "due" || !it.Overdue {
		t.Fatalf("свои даты: %+v", it)
	}
	if it := got[kids]; it.Start != "2026-05-05" || it.End != "2026-06-20" || it.StartFrom != "subtasks" || it.Children != 2 || it.Done != 1 || it.Pct != 50 {
		t.Fatalf("по подзадачам: %+v", it)
	}
	if it := got[byVer]; it.End != "2026-07-01" || it.EndFrom != "version" {
		t.Fatalf("по версии: %+v", it)
	}
	if it := got[open]; it.End != "" || it.EndFrom != "none" || it.StartFrom != "created" || !it.Open {
		t.Fatalf("без срока: %+v", it)
	}
	if rm.From > "2026-04-25" || rm.To < "2026-07-01" || rm.TodayX <= 0 || rm.TodayX >= 100 || len(rm.Ticks) < 2 {
		t.Fatalf("шкала: %s—%s today=%v ticks=%d", rm.From, rm.To, rm.TodayX, len(rm.Ticks))
	}
	if _, err := RoadmapOf(ctx, s, service.New(s), "nope", false); !errors.Is(err, i18n.ErrNotFound) {
		t.Fatalf("неизвестный проект: %v", err)
	}
}
