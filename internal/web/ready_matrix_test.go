package web

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// The rights of a user in a project as the server computes them, in the words of a preview.
func rightsNow(t *testing.T, svc *service.Service, user int64, project string) (can, own []string) {
	t.Helper()
	r, err := svc.Permissions().Rights(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range service.Permissions() {
		switch {
		case r.Can(p, project):
			can = append(can, p)
		case r.Own(p, project), r.Authored(p, project):
			own = append(own, p)
		}
	}
	return can, own
}

func minus(a, b []string) []string {
	var out []string
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

func TestReadyMatrixPreviewAndThreeUsers(t *testing.T) {
	srv, st := usersServer(t, "infra")
	svc := service.New(st)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	ids, people := map[string]int64{}, map[string]*sess{}
	for _, name := range []string{"olga", "kim", "vera", "gus"} {
		var u service.UserDTO
		json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "password": name + "-password-1", "role": "member"}, 201), &u)
		ids[name], people[name] = u.ID, mustLogin(t, srv, name, name+"-password-1")
	}
	preview := func(s *sess, path string, body map[string]any) service.RightsPreviewDTO {
		t.Helper()
		body["dry_run"] = true
		var p service.RightsPreviewDTO
		json.Unmarshal(s.want(t, "PUT", "/api/v1/projects/infra/access/"+path, body, 200), &p)
		delete(body, "dry_run")
		return p
	}
	// saves what was previewed and compares the effect with it, user by user
	saveShown := func(s *sess, path string, body map[string]any) service.RightsPreviewDTO {
		t.Helper()
		p := preview(s, path, body)
		type state struct{ can, own []string }
		before := map[string]state{}
		for name, id := range ids {
			c, o := rightsNow(t, svc, id, "infra")
			before[name] = state{c, o}
		}
		body["if_preview"] = p.Preview
		s.want(t, "PUT", "/api/v1/projects/infra/access/"+path, body, 200)
		shown := map[int64]*service.RightsChangeDTO{}
		for _, c := range p.Changes {
			shown[c.UserID] = c
		}
		for name, id := range ids {
			c, o := rightsNow(t, svc, id, "infra")
			x := shown[id]
			if x == nil {
				x = &service.RightsChangeDTO{}
			}
			was := before[name]
			if !slices.Equal(minus(c, was.can), x.Gained) || !slices.Equal(minus(was.can, c), x.Lost) ||
				!slices.Equal(minus(o, was.own), x.OwnGained) || !slices.Equal(minus(minus(was.own, o), c), x.OwnLost) {
				t.Errorf("%s %v: shown %+v, rights %v/%v were %v/%v", path, body, x, c, o, was.can, was.own)
			}
		}
		return p
	}
	member := func(kind, subject, role string) map[string]any {
		return map[string]any{"subject_kind": kind, "subject": subject, "role": role}
	}
	user := func(name string) string { return strconv.FormatInt(ids[name], 10) }

	saveShown(admin, "members", member("user", user("olga"), "administrator"))
	olga := people["olga"]
	saveShown(olga, "members", member("user", user("kim"), "contributor"))
	saveShown(olga, "members", member("user", user("vera"), "viewer"))
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "crew", "name": "Crew", "members": []int64{ids["gus"]}}, 201)
	p := saveShown(olga, "members", member("group", "crew", "developer"))
	if len(p.Changes) != 1 || p.Changes[0].UserID != ids["gus"] || !slices.Contains(p.Changes[0].Gained, "plan") {
		t.Errorf("through a group: %+v", p.Changes)
	}

	mine, own := made(t, admin, map[string]any{"assignee": "kim"})
	_, other := made(t, admin, map[string]any{"assignee": "olga"})
	free, _ := made(t, admin, map[string]any{})
	try := func(who, method, path string, body any, ok bool) {
		t.Helper()
		code, out := people[who].do(t, method, path, body)
		if (code < 300) != ok {
			t.Errorf("%s %s %s %v: %d %s", who, method, path, body, code, out)
		}
	}
	try("olga", "PATCH", other, map[string]any{"title": "owner edits"}, true)
	try("olga", "PATCH", other, map[string]any{"priority": "P1"}, true)
	try("olga", "PATCH", own, map[string]any{"assignee": "vera"}, true)
	try("olga", "PATCH", own, map[string]any{"assignee": "kim"}, true)
	try("kim", "POST", "/api/v1/issues", map[string]any{"title": "from kim", "project": "infra"}, true)
	try("kim", "PATCH", own, map[string]any{"title": "kim edits own"}, true)
	try("kim", "PATCH", own, map[string]any{"status": "in_progress"}, true)
	try("kim", "PATCH", own, map[string]any{"priority": "P1"}, false)
	try("kim", "PATCH", other, map[string]any{"title": "no"}, false)
	try("kim", "PATCH", other, map[string]any{"assignee": "kim"}, false)
	try("kim", "PATCH", fmt.Sprintf("/api/v1/issues/%d", free), map[string]any{"assignee": "kim"}, true)
	try("kim", "POST", other+"/comments", map[string]any{"text": "a note"}, true)
	try("vera", "GET", own, nil, true)
	try("vera", "POST", "/api/v1/issues", map[string]any{"title": "no", "project": "infra"}, false)
	try("vera", "PATCH", other, map[string]any{"title": "no"}, false)
	try("vera", "POST", own+"/comments", map[string]any{"text": "no"}, false)
	try("vera", "POST", own+"/watch", map[string]any{"watch": true}, true)
	try("vera", "POST", own+"/watch", map[string]any{"watch": true, "author": "kim"}, false)
	try("vera", "POST", own+"/watch", map[string]any{"watch": false}, true)

	var page struct {
		Key string `json:"key"`
	}
	json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", mine), nil, 200), &page)
	for _, who := range []string{"olga", "kim", "vera"} {
		if body := string(people[who].want(t, "GET", "/browse/"+page.Key, nil, 200)); !strings.Contains(body, "data-watch=") {
			t.Errorf("%s: no watch button on %s", who, page.Key)
		}
	}

	// the legacy editor/viewer path leaves the finer role alone
	role := func() string {
		var acc service.ProjectAccessDTO
		json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/infra/access", nil, 200), &acc)
		for _, m := range acc.Members {
			if m.SubjectKind == "user" && m.Subject == user("kim") {
				return m.Role
			}
		}
		return ""
	}
	legacy := func(who, r string, code int) {
		t.Helper()
		admin.want(t, "PUT", "/api/v1/projects/infra/members", map[string]any{"user_id": ids[who], "role": r}, code)
	}
	legacy("kim", "viewer", 409)
	legacy("kim", "editor", 409)
	legacy("vera", "viewer", 200)
	if got := role(); got != "contributor" {
		t.Errorf("role after the legacy path: %q", got)
	}

	// changed since the preview: nothing is saved
	stale := preview(olga, "members", member("group", "crew", "viewer"))
	admin.want(t, "PATCH", "/api/v1/groups/crew", map[string]any{"members": []int64{ids["gus"], ids["kim"]}}, 200)
	body := member("group", "crew", "viewer")
	body["if_preview"] = stale.Preview
	olga.want(t, "PUT", "/api/v1/projects/infra/access/members", body, 409)
	saveShown(olga, "members", member("group", "crew", "viewer"))

	// scheme of the project
	var sc service.SchemeDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/permission-schemes",
		map[string]any{"name": "Narrow", "grants": map[string][]string{"browse": {"administrator", "contributor"}, "edit": {"@assignee"}}}, 201), &sc)
	old := preview(admin, "scheme", map[string]any{"scheme": sc.ID})
	if len(old.Changes) == 0 {
		t.Fatal("nothing shown")
	}
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", sc.ID),
		map[string]any{"grants": map[string][]string{"browse": {"administrator"}}}, 200)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/scheme", map[string]any{"scheme": sc.ID, "if_preview": old.Preview}, 409)
	saveShown(admin, "scheme", map[string]any{"scheme": sc.ID})
	olga.want(t, "PUT", "/api/v1/projects/infra/access/scheme", map[string]any{"scheme": 0, "dry_run": true}, 403)
	saveShown(admin, "scheme", map[string]any{"scheme": 0})
	saveShown(olga, "members", member("user", user("kim"), ""))
}

func TestProjectOwnerAtCreation(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	var u service.UserDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "olga", "password": "olga-password-1", "role": "member"}, 201), &u)
	agentWithRole(t, srv, admin, "bot-dev", "developer")
	roles := func(project string) map[string]string {
		var acc service.ProjectAccessDTO
		json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/"+project+"/access", nil, 200), &acc)
		out := map[string]string{}
		for _, m := range acc.Members {
			out[m.Subject] = m.Role
		}
		return out
	}
	bot := strconv.FormatInt(userByAuthor(t, admin, "bot-dev").ID, 10)

	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "plain"}, 201)
	if got := roles("plain"); len(got) != 2 || got[bot] != "developer" {
		t.Errorf("without an owner: %v", got)
	}
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "hers", "owner": "Olga"}, 201)
	if got := roles("hers"); got[strconv.FormatInt(u.ID, 10)] != "administrator" || got[bot] != "developer" || len(got) != 3 {
		t.Errorf("with an owner: %v", got)
	}
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "none", "owner": "nobody"}, 404)
	admin.want(t, "GET", "/api/v1/projects/none/access", nil, 404)
}
