package store

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

func TestSprintTotalsOfEveryKindOfSprint(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	fill := func(name string) *Sprint {
		sp := MkSprint(t, s, "infra", name, 0)
		for _, c := range []struct {
			project, status string
			points          int
		}{
			{"infra", "", 5}, {"infra", "", 0}, {"infra", "done", 3}, {"infra", "done", 0},
			{"infra", "cancelled", 8}, {"infra", "cancelled", 0}, {"other", "done", 13}, {"other", "", 0},
		} {
			id := Mk(t, s, name, func(n *NewTask) {
				n.Project, n.Sprint = c.project, name
				if c.points > 0 {
					n.Points = PtrInt(c.points)
				}
			})
			if c.status != "" {
				SetStatus(t, s, id, c.status)
			}
		}
		return sp
	}
	closed, active := fill("past"), (*Sprint)(nil)
	Must(t, ErrOnly(s.StartSprint(ctx, closed.ID, SprintInput{Author: "test"})))
	Must(t, ErrOnly(s.CompleteSprint(ctx, closed.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	active = fill("running")
	Must(t, ErrOnly(s.StartSprint(ctx, active.ID, SprintInput{Author: "test"})))
	fill("later")
	MkSprint(t, s, "infra", "empty", 0)

	type totals struct {
		tasks, done, points, donePoints, unestimated int
		partial                                      bool
	}
	check := func(who string, ctx context.Context, full totals) {
		t.Helper()
		all, err := scanSprints(ctx, s.DB, "1 = 1")
		Must(t, err)
		if len(all) != 4 {
			t.Fatalf("%s: %d sprints", who, len(all))
		}
		one := func(sp *issue.Sprint) totals {
			return totals{sp.Tasks, sp.Done, sp.Points, sp.DonePoints, sp.Unestimated, sp.Partial}
		}
		for _, sp := range all {
			want := full
			if sp.Name == "empty" {
				want = totals{}
			}
			if got := one(sp); got != want {
				t.Errorf("%s, %s in the list: %+v, want %+v", who, sp.Name, got, want)
			}
			alone, err := scanSprints(ctx, s.DB, "s.id = ?", sp.ID)
			Must(t, err)
			if len(alone) != 1 || one(alone[0]) != want {
				t.Errorf("%s, %s alone: %+v, want %+v", who, sp.Name, alone, want)
			}
		}
	}
	check("owner", ctx, totals{6, 3, 21, 16, 3, false})
	viewer := WithPrincipal(ctx, &Principal{UserID: 99, Name: "v", Roles: map[string]string{"infra": "viewer"}})
	check("viewer of one project", viewer, totals{4, 2, 8, 3, 2, true})
	nobody := WithPrincipal(ctx, &Principal{UserID: 98, Name: "n", Roles: map[string]string{"third": "viewer"}})
	check("viewer of none of the issues", nobody, totals{partial: true})
}
