package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Снимок экрана статуса и счётчиков дашборда (DOSKA-138). Снят с master до
// рефакторинга ролей: после него ключи, числа, подписи и JQL строк те же.
// Обновить: UPDATE_SNAPSHOT=1 go test -run TestStatusRolesSnapshot (осознанно).
func TestStatusRolesSnapshot(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	statusWF(t, s, "w")
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	in := func(n *NewTask) { n.Project = "w"; n.Assignee = "claude-dev" }
	for _, st := range []string{"ready", "in_progress", "testing", "review", "waiting_owner", "waiting_device", "done"} {
		clock = clock.Add(time.Hour)
		mk(t, s, "задача "+st, in, withStatus(st), withPoints(2))
	}
	blocker := mk(t, s, "блокер", in, withStatus("in_progress"))
	mk(t, s, "держат", in, func(n *NewTask) { n.BlockedBy = []int64{blocker} })
	mk(t, s, "в infra", func(n *NewTask) { n.Project = "infra"; n.Assignee = "claude-dev" })
	mk(t, s, "в infra в работе", func(n *NewTask) { n.Project = "infra"; n.Assignee = "claude-dev" }, withStatus("in_progress"))
	clock = clock.Add(24 * time.Hour)

	type list struct {
		Key, Title, Href string
		Total            int
		Rows             []string
	}
	out := map[string]any{}
	for _, sc := range [][2]string{{"", ""}, {"w", ""}, {"infra", ""}} {
		rep, err := s.Status(ctx, sc[0], sc[1])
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
	d, err := s.Dashboard(ctx, "claude-dev")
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
