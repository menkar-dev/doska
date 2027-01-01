package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// The way to the backlog through To Do is two transitions, and each is asked.
func TestStartedToBacklogAsksEveryStep(t *testing.T) {
	e := newExtEnv(t)
	f := store.DoskaFlow()
	f.Statuses[1].Queue = true
	var wf struct{ ID int64 }
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/workflows", map[string]any{"name": f.Name, "statuses": f.Statuses, "transitions": f.Transitions}, 201), &wf))
	e.owner.want(t, "POST", "/api/v1/projects/infra/workflow", map[string]any{"workflow_id": wf.ID}, 200)
	e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "Sprint 1"}, 201)
	var card struct{ ID int64 }
	store.Must(t, json.Unmarshal(e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "plain", "project": "infra"}, 201), &card))
	id := card.ID
	e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"sprint": "Sprint 1"}, 200)
	e.move(t, id, "in_progress", false, 200)
	state := func() string {
		tk, err := e.st.Get(context.Background(), id)
		store.Must(t, err)
		return fmt.Sprint(tk.Status, " ", tk.SprintName)
	}
	leave := func(code int) string {
		return string(e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"sprint": ""}, code))
	}
	for _, step := range []string{"ready", "backlog"} {
		e.install(t, "keep"+step, "1.0.0", `if e.to.key == "`+step+`" then return doska.refuse("stays in the sprint") end`)
		e.use(t, "keep"+step, "infra", false)
		if out := leave(400); !strings.Contains(out, "stays in the sprint") {
			t.Errorf("%s: %s", step, out)
		}
		if got := state(); got != "in_progress Sprint 1" {
			t.Errorf("%s: %s", step, got)
		}
		e.owner.want(t, "PUT", "/api/v1/projects/infra/extensions/keep"+step, map[string]any{"on": false}, 200)
	}

	// The right to plan without the right to change status.
	rights := issue.ComputeRights(issue.RightsFacts{
		Members:       []issue.ProjectMember{{Project: "infra", SubjectKind: issue.SubjectUser, Subject: "99", Role: issue.RoleKeyDeveloper}},
		Projects:      map[string]int64{"infra": 0},
		DefaultScheme: 1,
		Grants:        map[int64]map[string][]string{1: {issue.RoleKeyDeveloper: {issue.PermBrowse, issue.PermEdit, issue.PermPlan}}},
	})
	ctx := issue.WithWriter(context.Background(), &issue.Principal{UserID: 99, Name: "p", Author: "p", Rights: rights})
	none := ""
	if _, err := e.st.Update(ctx, id, store.Patch{Sprint: &none, Author: "p"}); err == nil || !strings.Contains(err.Error(), "transition") {
		t.Errorf("без права перехода: %v", err)
	}
	if got := state(); got != "in_progress Sprint 1" {
		t.Errorf("без права: %s", got)
	}

	leave(200)
	if got := state(); got != "backlog " {
		t.Errorf("без помех: %s", got)
	}
}
