//go:build ui

package web

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestBrowserLaneDragNeedsAssignDOSKA287(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		zed := u.person("zed")
		var schemes struct {
			Items []struct {
				ID     int64
				Grants map[string][]string
			}
		}
		u.login()
		if got := u.send("POST", "/api/v1/roles", `{"key":"crew","name":"Crew"}`); got != "201" {
			u.Fatalf("role: %s", got)
		}
		if err := json.Unmarshal([]byte(u.jsStr(`fetch("/api/v1/permission-schemes").then((r) => r.text())`)), &schemes); err != nil {
			u.Fatalf("schemes: %v", err)
		}
		grants := schemes.Items[0].Grants
		for _, p := range []string{"browse", "transition", "take"} {
			grants[p] = append(grants[p], "crew")
		}
		patch, _ := json.Marshal(map[string]any{"grants": grants})

		other := u.task("alpha", "Theirs", map[string]any{"assignee": "bob", "status": "in_progress"})
		free := u.task("alpha", "Free", map[string]any{"status": "in_progress"})
		u.task("alpha", "Mine", map[string]any{"assignee": "zed", "status": "in_progress"})

		if got := u.send("PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", schemes.Items[0].ID), string(patch)); got != "200" {
			u.Fatalf("scheme: %s", got)
		}
		if got := u.send("PUT", "/api/v1/projects/alpha/access/members", fmt.Sprintf(`{"subject_kind":"user","subject":"%d","role":"crew"}`, zed.ID)); got != "200" {
			u.Fatalf("member: %s", got)
		}

		drag := func(task int64, lane, status string) bool {
			var r dragResult
			u.js(fmt.Sprintf(dragJS, jsq(cardSel(task)), jsq(`.board .col[data-lane="`+lane+`"][data-drop-status="`+status+`"]`)), &r)
			if r.Err != "" {
				u.Fatalf("drag: %s", r.Err)
			}
			return r.Accepted
		}
		open := func() {
			u.open("/?project=alpha&lanes=assignee")
			u.wait("lanes", `!!document.querySelector('.board .col[data-lane="a:zed"]')`)
		}

		// the owner holds assign: every lane accepts
		open()
		if !drag(other.ID, "a:zed", "review") {
			u.Errorf("with assign another lane refuses the drop")
		}
		u.waitToast("State changed", false)
		u.patch(other.ID, map[string]any{"status": "in_progress"})

		if err := u.p.call(u.ctx, "Network.clearBrowserCookies", nil, nil); err != nil {
			u.Fatalf("cookies: %v", err)
		}
		u.loginUser("zed", "zed-password-1")
		open()
		if drag(other.ID, "a:zed", "review") {
			u.Errorf("another's issue was accepted in one's own lane")
		}
		if drag(free.ID, "a:bob", "review") {
			u.Errorf("a free issue was accepted in another's lane")
		}
		if !drag(free.ID, "a:zed", "review") {
			u.Errorf("take does not reach one's own lane")
		}
		u.waitToast("State changed", false)
		open()
		if !drag(other.ID, "a:bob", "review") {
			u.Errorf("a move within the lane is closed")
		}
		u.waitToast("State changed", false)
	})
}
