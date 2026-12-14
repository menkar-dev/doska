package web

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Снимок экрана статуса и счётчиков дашборда. Снят с master до рефакторинга ролей:
// после него ключи, числа, подписи и JQL строк те же.
func TestStatusRolesSnapshot(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	in := func(n *store.NewTask) { n.Project = "w"; n.Assignee = "claude-dev" }
	for _, st := range []string{"ready", "in_progress", "testing", "review", "waiting_owner", "waiting_device", "done"} {
		clock = clock.Add(time.Hour)
		store.Mk(t, s, "задача "+st, in, store.WithStatus(st), store.WithPoints(2))
	}
	blocker := store.Mk(t, s, "блокер", in, store.WithStatus("in_progress"))
	store.Mk(t, s, "держат", in, func(n *store.NewTask) { n.BlockedBy = []int64{blocker} })
	store.Mk(t, s, "в infra", func(n *store.NewTask) { n.Project = "infra"; n.Assignee = "claude-dev" })
	store.Mk(t, s, "в infra в работе", func(n *store.NewTask) { n.Project = "infra"; n.Assignee = "claude-dev" }, store.WithStatus("in_progress"))
	clock = clock.Add(24 * time.Hour)

	type list struct {
		Key, Title, Href string
		Total            int
		Rows             []string
	}
	out := map[string]any{}
	for _, sc := range [][2]string{{"", ""}, {"w", ""}, {"infra", ""}} {
		rep, err := view.Status(ctx, s, sc[0], sc[1])
		if err != nil {
			t.Fatal(err)
		}
		var lists []list
		for _, l := range rep.Lists {
			x := list{Key: l.Key, Title: l.Title, Href: l.Href, Total: l.Total}
			for _, r := range l.Rows {
				x.Rows = append(x.Rows, r.Key)
			}
			lists = append(lists, x)
		}
		out["status:"+sc[0]] = map[string]any{"total": rep.Total, "counters": rep.Counters, "projects": rep.Projects, "epics": rep.Epics, "lists": lists}
	}
	d, err := view.DashboardOf(ctx, s, service.New(s), "claude-dev")
	if err != nil {
		t.Fatal(err)
	}
	out["dash"] = map[string]any{"mine": d.MineCounts, "board": d.BoardCounts}
	got, _ := json.MarshalIndent(out, "", " ")
	const golden = "testdata/status_roles_snapshot.json"
	if os.Getenv("UPDATE_SNAPSHOT") != "" {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if string(want) != string(got) {
		t.Errorf("снимок разошёлся с master:\n--- want\n%s\n--- got\n%s", want, got)
	}
}
