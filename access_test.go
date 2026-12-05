package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type accessWorld struct {
	a, b, adm *sess
	dID, tID  int64 // задача DOSKA и задача TRACKER
	sprintID  int64
}

// accessSetup: DOSKA и TRACKER по задаче в одном спринте; A — editor DOSKA, B — viewer TRACKER.
func accessSetup(t *testing.T) (*accessWorld, *Store) {
	t.Helper()
	srv, st := usersServer(t)
	ctx := context.Background()
	for _, p := range []string{"doska", "tracker"} {
		if _, err := st.CreateProject(ctx, ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	three, five := 3, 5
	d, err := st.Create(ctx, NewTask{Title: "doska secret-d", Project: "doska", Points: &three, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	tt, err := st.Create(ctx, NewTask{Title: "tracker secret-t", Project: "tracker", Points: &five, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	sp, err := st.CreateSprint(ctx, SprintInput{Name: ptr("Sprint X"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{d.ID, tt.ID} {
		if _, err := st.Update(ctx, id, Patch{Sprint: ptr(itoa(sp.ID)), Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Link(ctx, d.ID, "blocks", tt.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Comment(ctx, tt.ID, "claude", "hello @alice"); err != nil {
		t.Fatal(err)
	}
	ua, _ := st.CreateUser(ctx, UserInput{Username: "alice", Password: "alice-password-1"})
	ub, _ := st.CreateUser(ctx, UserInput{Username: "bob", Password: "bob-password-123"})
	st.SetMember(ctx, "doska", ua.ID, roleEditor)
	st.SetMember(ctx, "tracker", ub.ID, roleViewer)
	w := &accessWorld{dID: d.ID, tID: tt.ID, sprintID: sp.ID,
		a: mustLogin(t, srv, "alice", "alice-password-1"), b: mustLogin(t, srv, "bob", "bob-password-123"),
		adm: mustLogin(t, srv, "owner", "owner-password-1")}
	w.a.srv, w.b.srv, w.adm.srv = srv, srv, srv
	return w, st
}

func TestVisibilityEverywhere(t *testing.T) {
	w, _ := accessSetup(t)
	dKey, tKey := fmt.Sprint(w.dID), fmt.Sprint(w.tID)
	cases := []struct {
		who          *sess
		name         string
		see, hide    string // подстроки: есть и нет в ответе
		hiddenTaskID string
	}{
		{w.a, "alice", "secret-d", "secret-t", tKey},
		{w.b, "bob", "secret-t", "secret-d", dKey},
	}
	for _, c := range cases {
		for _, path := range []string{
			"/api/tasks", "/api/tasks?backlog=1", "/api/tasks?q=secret", "/api/search?jql=" + "project%20is%20not%20empty",
			"/api/search?jql=text~secret", "/api/summary", "/api/activity", "/api/projects", "/api/status", "/api/dashboard",
			"/api/sprints/" + fmt.Sprint(w.sprintID), "/api/tasks/" + fmt.Sprint(c.hiddenTaskID) + "x",
		} {
			code, out := c.who.do(t, "GET", path, nil)
			if code >= 500 {
				t.Errorf("%s %s: %d %s", c.name, path, code, out)
			}
			if strings.Contains(string(out), c.hide) {
				t.Errorf("%s %s: виден чужой текст %q: %s", c.name, path, c.hide, out)
			}
		}
		// Чужая задача по номеру — 404 везде, где есть задача.
		for _, p := range []string{"/api/tasks/%s", "/api/tasks/%s/attachments", "/api/tasks/%s/worklog", "/api/tasks/%s/watchers"} {
			c.who.want(t, "GET", fmt.Sprintf(p, c.hiddenTaskID), nil, 404)
		}
		c.who.want(t, "GET", "/browse/"+c.hiddenTaskID, nil, 404)
		c.who.want(t, "PATCH", "/api/tasks/"+c.hiddenTaskID, map[string]any{"title": "x"}, 404)
		c.who.want(t, "POST", "/api/tasks/"+c.hiddenTaskID+"/comments", map[string]any{"text": "x"}, 404)
	}
	// Список — только своё.
	var list struct{ Tasks []Task }
	json.Unmarshal(w.a.want(t, "GET", "/api/tasks", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != w.dID {
		t.Fatalf("alice видит %+v", list.Tasks)
	}
	// Связь на скрытую задачу — пустая ссылка без номера и заголовка.
	out := w.a.want(t, "GET", "/api/tasks/"+dKey, nil, 200)
	if strings.Contains(string(out), "secret-t") {
		t.Errorf("заголовок скрытой задачи в связях: %s", out)
	}
	var det TaskDetail
	json.Unmarshal(out, &det)
	if len(det.Relations.Blocks) != 1 || !det.Relations.Blocks[0].Hidden || det.Relations.Blocks[0].ID != 0 {
		t.Errorf("связь не скрыта: %+v", det.Relations.Blocks)
	}
	// Спринт общий, суммы — по видимым задачам.
	var sp Sprint
	spGet := func(who *sess) Sprint {
		var v struct{ Sprint }
		raw := who.want(t, "GET", "/api/sprints/"+fmt.Sprint(w.sprintID), nil, 200)
		if json.Unmarshal(raw, &v) != nil || v.ID == 0 {
			var o struct{ Sprint Sprint }
			json.Unmarshal(raw, &o)
			return o.Sprint
		}
		return v.Sprint
	}
	sp = spGet(w.a)
	if sp.Points != 3 || sp.Tasks != 1 {
		t.Errorf("спринт у alice: %+v", sp)
	}
	sp = spGet(w.b)
	if sp.Points != 5 || sp.Tasks != 1 {
		t.Errorf("спринт у bob: %+v", sp)
	}
	sp = spGet(w.adm)
	if sp.Points != 8 || sp.Tasks != 2 {
		t.Errorf("спринт у администратора: %+v", sp)
	}
	// Проекты.
	var pr struct{ Projects []Project }
	json.Unmarshal(w.b.want(t, "GET", "/api/projects", nil, 200), &pr)
	if len(pr.Projects) != 1 || pr.Projects[0].Key != "tracker" {
		t.Errorf("проекты bob: %+v", pr.Projects)
	}
	w.b.want(t, "GET", "/api/projects/doska/versions", nil, 404)
	w.a.want(t, "GET", "/api/reports/flow?project=tracker", nil, 404)
	w.a.want(t, "GET", "/api/roadmap?project=tracker", nil, 404)
	w.a.want(t, "GET", "/api/activity?project=tracker", nil, 404)
}

func TestRolesWrite(t *testing.T) {
	w, _ := accessSetup(t)
	dKey, tKey := fmt.Sprint(w.dID), fmt.Sprint(w.tID)
	// viewer ничего не пишет.
	w.b.want(t, "PATCH", "/api/tasks/"+tKey, map[string]any{"title": "x"}, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/comments", map[string]any{"text": "x"}, 403)
	w.b.want(t, "POST", "/api/tasks", map[string]any{"title": "x", "project": "tracker"}, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/worklog", map[string]any{"time": "1h"}, 403)
	w.b.want(t, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{w.tID}, "category": "active"}, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/move", map[string]any{}, 403)
	// Создать в чужом проекте — 404.
	w.b.want(t, "POST", "/api/tasks", map[string]any{"title": "x", "project": "doska"}, 404)
	// editor пишет в своём, не в чужом.
	w.a.want(t, "PATCH", "/api/tasks/"+dKey, map[string]any{"title": "renamed secret-d"}, 200)
	w.a.want(t, "POST", "/api/tasks/"+dKey+"/comments", map[string]any{"text": "ok"}, 201)
	w.a.want(t, "POST", "/api/tasks", map[string]any{"title": "n", "project": "doska"}, 201)
	w.a.want(t, "POST", "/api/tasks/"+dKey+"/links", map[string]any{"type": "relates_to", "to": w.tID}, 404)
	// Настройки — только администратор.
	for _, c := range []struct {
		m, p string
		body any
	}{
		{"POST", "/api/projects", map[string]any{"key": "zzz"}}, {"POST", "/api/sprints", map[string]any{"name": "Sprint Z"}},
		{"POST", "/api/labels", map[string]any{"key": "zzz"}}, {"POST", "/api/workflows", map[string]any{"name": "zzz"}},
		{"POST", "/api/sprints/" + fmt.Sprint(w.sprintID) + "/start", map[string]any{}}, {"GET", "/api/audit", nil},
	} {
		w.a.want(t, c.m, c.p, c.body, 403)
	}
	w.adm.want(t, "PATCH", "/api/tasks/"+tKey, map[string]any{"title": "by admin"}, 200)
}

func TestInboxIsPersonalAndVisible(t *testing.T) {
	w, st := accessSetup(t)
	// Упоминание alice в видимой ей задаче и в скрытой.
	ctx := context.Background()
	st.Watch(ctx, w.dID, "alice", true)
	st.Watch(ctx, w.tID, "alice", true)
	st.Comment(ctx, w.dID, "claude", "ping @alice visible")
	st.Comment(ctx, w.tID, "claude", "ping @alice hidden-text")
	out := string(w.a.want(t, "GET", "/api/notifications", nil, 200))
	if strings.Contains(out, "hidden-text") || !strings.Contains(out, "visible") {
		t.Errorf("входящие alice: %s", out)
	}
	out = string(w.b.want(t, "GET", "/api/notifications", nil, 200))
	if strings.Contains(out, "visible") || strings.Contains(out, "hidden-text") {
		t.Errorf("чужие уведомления у bob: %s", out)
	}
}
