package web

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func newBoard(t *testing.T) (*store.Store, *sess) {
	t.Helper()
	st := store.OpenNewBoard(t)
	return st, mustLogin(t, usersServerOn(t, st), "owner", "owner-password-1")
}

func TestNewBoardFromFirstProjectToDone(t *testing.T) {
	_, o := newBoard(t)
	o.want(t, "POST", "/api/v1/projects", map[string]any{"key": "first"}, 201)
	if got := strings.Join(columnsOf(t, o, "first"), ","); got != "to_do,in_progress,review,qa,waiting_owner,done,cancelled" {
		t.Fatalf("the first project works by %s", got)
	}
	id, path := made(t, o, map[string]any{"project": "first"})
	if s := issueStatus(t, o, id); s != "to_do" {
		t.Fatalf("a new issue is in %s", s)
	}
	var sp struct{ ID int64 }
	json.Unmarshal(o.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201), &sp)
	o.want(t, "POST", fmt.Sprintf("/api/v1/sprints/%d/start", sp.ID), map[string]any{}, 200)
	o.want(t, "PATCH", path, map[string]any{"sprint": "S1"}, 200)
	page := string(o.want(t, "GET", "/?project=first", nil, 200))
	if cards, _ := boardCards(page, "to_do"); !slices.Equal(cards, []string{"FIRST-1"}) {
		t.Errorf("To Do of the sprint holds %v", cards)
	}
	o.want(t, "PATCH", path, map[string]any{"status": "done"}, 400)
	for _, s := range []string{"in_progress", "review", "qa", "done"} {
		o.want(t, "PATCH", path, map[string]any{"status": s}, 200)
	}
	page = string(o.want(t, "GET", "/?project=first", nil, 200))
	if cards, _ := boardCards(page, "done"); !slices.Equal(cards, []string{"FIRST-1"}) {
		t.Errorf("Done of the sprint holds %v", cards)
	}
	for _, p := range []string{"/backlog", "/sprints", "/reports", fmt.Sprintf("/sprints/%d/plan", sp.ID), "/settings/projects/first"} {
		o.want(t, "GET", p, nil, 200)
	}
}

func TestNewBoardBetweenModes(t *testing.T) {
	st, o := newBoard(t)
	mode := func(project, to string) int {
		t.Helper()
		var got struct{ Moved int }
		json.Unmarshal(o.want(t, "PUT", "/api/v1/projects/"+project+"/mode", map[string]any{"mode": to}, 200), &got)
		return got.Moved
	}
	status := func(id int64) string {
		t.Helper()
		x, err := st.Get(t.Context(), id)
		store.Must(t, err)
		return x.Status
	}

	// begun simple
	o.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	if got := strings.Join(columnsOf(t, o, "fair"), ","); got != "to_do,in_progress,waiting_owner,done,cancelled" {
		t.Fatalf("columns of a simple project: %s", got)
	}
	a, _ := made(t, o, map[string]any{"project": "fair"})
	b, _ := made(t, o, map[string]any{"project": "fair", "status": "in_progress"})
	for _, to := range []string{"full", "simple", "full"} {
		if n := mode("fair", to); n != 0 || status(a) != "to_do" || status(b) != "in_progress" {
			t.Errorf("to %s: %d moved, %s and %s", to, n, status(a), status(b))
		}
	}

	// begun full
	o.want(t, "POST", "/api/v1/projects", map[string]any{"key": "shop"}, 201)
	c, path := made(t, o, map[string]any{"project": "shop"})
	for _, s := range []string{"in_progress", "review"} {
		o.want(t, "PATCH", path, map[string]any{"status": s}, 200)
	}
	d, _ := made(t, o, map[string]any{"project": "shop"})
	for _, to := range []string{"simple", "full"} {
		if n := mode("shop", to); n != 0 || status(c) != "review" || status(d) != "to_do" {
			t.Errorf("to %s: %d moved, %s and %s", to, n, status(c), status(d))
		}
	}
}
