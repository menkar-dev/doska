package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func TestDashboard(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	for _, k := range []string{"web", "ops"} {
		store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"})))
	}
	in := func(p string) func(*store.NewTask) { return func(n *store.NewTask) { n.Project = p } }
	who := func(a string) func(*store.NewTask) { return func(n *store.NewTask) { n.Assignee = a } }
	a := store.Mk(t, s, "<em>моя в работе</em>", in("infra"), who(store.Owner()), store.WithStatus("in_progress"))
	b := store.Mk(t, s, "моя в бэклоге", in("infra"), who(store.Owner()), func(n *store.NewTask) { n.Priority = "P0" })
	c := store.Mk(t, s, "ждёт мою", in("infra"), who("claude-a"), func(n *store.NewTask) { n.BlockedBy = []int64{a} })
	w := store.Mk(t, s, "ждёт owner", in("infra"), who("claude-a"), store.WithStatus("waiting_owner"))
	store.Mk(t, s, "моя готовая", in("infra"), who(store.Owner()), store.WithStatus("done"))
	arch := store.Mk(t, s, "в архиве", in("web"), who(store.Owner()))
	store.Must(t, store.ErrOnly(s.ArchiveProject(ctx, "web", true, "test")))
	sp := store.MkSprint(t, s, "infra", "Идущий", 0)
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})))
	store.MkSprint(t, s, "ops", "Будущий", 0)
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("2.0"), ReleaseDate: store.Ptr("2026-12-20"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("1.5"), ReleaseDate: store.Ptr("2026-12-10"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "ops", store.VersionInput{Name: store.Ptr("x"), Author: "test"})))

	d, err := New(s).Reports().Dashboard(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	ids := func(ts []*store.Task) (out []int64) {
		for _, t := range ts {
			out = append(out, t.ID)
		}
		return
	}
	if d.Who != store.Owner() || d.MineTotal != 2 || len(d.Mine) != 2 || d.Mine[0].ID != a || d.Mine[1].ID != b {
		t.Fatalf("мои: %+v %v", d, ids(d.Mine))
	}
	for _, x := range d.Mine {
		if x.ID == arch {
			t.Fatal("задача архивного проекта в моих")
		}
	}
	if len(d.WaitingOnMe) != 2 || d.WaitingOnMe[0].Task.ID != w || d.WaitingOnMe[1].Task.ID != c || d.WaitingOnMe[1].Reason != "waits for INF-1" {
		t.Fatalf("ждут меня: %+v", d.WaitingOnMe)
	}
	if d.WaitingOnMe[0].Reason != d.WaitingOnMe[0].Task.StatusLabel {
		t.Errorf("причина у статуса «ждёт owner»: %q", d.WaitingOnMe[0].Reason)
	}
	if n := d.BoardCounts[len(d.BoardCounts)-1]; n.Key != "blocked" || n.N != 1 {
		t.Errorf("заблокированных на доске: %+v", n)
	}
	if len(d.Blockers) != 1 || d.Blockers[0].Task.ID != a || len(d.Blockers[0].Blocked) != 1 || d.Blockers[0].Blocked[0] != c {
		t.Fatalf("блокеры: %+v", d.Blockers)
	}
	if len(d.Sprints) != 1 || d.Sprints[0].ID != sp.ID {
		t.Fatalf("спринты: %+v", d.Sprints)
	}
	if len(d.Releases) != 2 || d.Releases[0].Name != "1.5" || d.Releases[1].Name != "x" {
		t.Fatalf("релизы: %+v", d.Releases)
	}

	// The owner is not among those waiting.
	d, err = New(s).Reports().Dashboard(ctx, "claude-a")
	if err != nil || d.MineTotal != 2 || len(d.WaitingOnMe) != 0 {
		t.Fatalf("агент: %v %+v", err, d)
	}
	store.SetStatus(t, s, a, "done")
	if d, _ := New(s).Reports().Dashboard(ctx, "me"); len(d.Blockers) != 0 || len(d.WaitingOnMe) != 1 {
		t.Fatalf("после закрытия блокера: %+v", d)
	}
	for _, bad := range []string{"agents", "none"} {
		if _, err := New(s).Reports().Dashboard(ctx, bad); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}
