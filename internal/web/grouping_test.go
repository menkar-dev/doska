package web

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Every name and value here is made up.

var fieldGroupRe = regexp.MustCompile(`data-group="(?:s\d+:|s:|b:)?([^"]+)"`)

func groupKeysOf(page []byte) []string {
	var out []string
	for _, m := range fieldGroupRe.FindAllStringSubmatch(string(page), -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

func TestGroupingByOwnFields(t *testing.T) {
	srv, _ := usersServer(t, "alpha", "beta")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, miaSess := newUser(t, admin, "mia")
	sam, _ := newUser(t, admin, "sam")
	setRole(t, admin, "alpha", mia.ID, "developer")
	setRole(t, admin, "beta", sam.ID, "developer")
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Env", "type": "select",
		"options": []map[string]any{{"name": "Prod"}, {"name": "Stage", "color": "#00ff00"}, {"name": "Lab"}}}, 201)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Buddy", "type": "user"}, 201)
	admin.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Note", "type": "text"}, 201)
	var sprint struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "Cycle 1"}, 201), &sprint)
	issue := func(project string, sp int64, points int, fields map[string]any) {
		body := map[string]any{"title": "T", "project": project, "estimate": points, "fields": fields}
		if sp != 0 {
			body["sprint"] = sp
		}
		admin.want(t, "POST", "/api/v1/issues", body, 201)
	}
	// stage comes first by number and name, prod first by the order of the options
	for _, sp := range []int64{0, sprint.ID} {
		issue("alpha", sp, 3, map[string]any{"cf_env": "stage", "cf_buddy": "mia"})
		issue("alpha", sp, 2, map[string]any{})
		issue("alpha", sp, 5, map[string]any{"cf_env": "prod"})
		issue("beta", sp, 1, map[string]any{"cf_env": "lab", "cf_buddy": "sam"})
	}
	pages := []string{"/?sprint=&lanes=", "/?sprint=" + strconv.FormatInt(sprint.ID, 10) + "&lanes=", "/backlog?group=",
		"/search?jql=" + url.QueryEscape("project in (alpha, beta)") + "&group=", "/sprints?group=", "/sprints/plan?group="}
	for _, p := range pages {
		for field, want := range map[string][]string{"cf_env": {"o:prod", "o:stage", "o:lab", "none"}, "cf_buddy": {"u:mia", "u:sam", "none"}} {
			if strings.HasPrefix(p, "/?") {
				want = append(want[:len(want)-1:len(want)-1], "uncat")
			}
			page := admin.want(t, "GET", p+field, nil, 200)
			if got := groupKeysOf(page); !slices.Equal(got, want) {
				t.Errorf("%s%s: groups %v, want %v", p, field, got, want)
			}
			if !strings.Contains(string(page), `data-group-mode="cf_env"`) || strings.Contains(string(page), `data-group-mode="cf_note"`) {
				t.Errorf("%s%s: the switch offers select and user fields only", p, field)
			}
		}
		// the hidden project gives neither its values nor its people
		theirs := admin.want(t, "GET", p+"cf_buddy", nil, 200)
		mine := miaSess.want(t, "GET", p+"cf_buddy", nil, 200)
		if !strings.Contains(string(theirs), `data-group="u:sam"`) && !strings.Contains(string(theirs), `:u:sam"`) {
			t.Errorf("%s: the administrator does not see sam", p)
		}
		if slices.Contains(groupKeysOf(mine), "u:sam") {
			t.Errorf("%s: a person of a hidden project is shown", p)
		}
	}
	head := string(admin.want(t, "GET", "/search?jql="+url.QueryEscape("project = alpha")+"&group=cf_env", nil, 200))
	for _, want := range []string{`>Prod</span>`, `--c:#00ff00`, `>No value</span>`, "2 issues · 10 SP"} {
		if !strings.Contains(head, want) {
			t.Errorf("the groups have no %q", want)
		}
	}
	if lane := string(admin.want(t, "GET", "/?sprint=&lanes=cf_env", nil, 200)); !strings.Contains(lane, "data-lanes-field") {
		t.Error("lanes of an own field are not marked")
	}

	count := func() int64 {
		done := store.CountQueries()
		admin.want(t, "GET", "/sprints?group=cf_env", nil, 200)
		return done()
	}
	few := count()
	admin.want(t, "PATCH", "/api/v1/fields/cf_env", map[string]any{"options": []map[string]any{
		{"id": "prod", "name": "Prod"}, {"id": "stage", "name": "Stage"}, {"id": "lab", "name": "Lab"}, {"name": "Edge"}}}, 200)
	issue("alpha", 0, 1, map[string]any{"cf_env": "edge"})
	if many := count(); many != few {
		t.Errorf("queries: %d with one group more, %d before", many, few)
	}

	// a field switched off in the only chosen project is not offered there
	admin.want(t, "PUT", "/api/v1/field-config?project=alpha", map[string]any{"fields": []any{
		map[string]any{"key": "cf_env", "on_view": false, "on_create": false}}}, 200)
	in := func(projects string) string { return "/search?jql=" + url.QueryEscape("project "+projects) + "&group=" }
	for path, offered := range map[string]bool{"/backlog?project=alpha&group=": false, "/sprints?project=alpha&group=": false,
		"/sprints/plan?project=alpha&group=": false, "/?sprint=&project=alpha&lanes=": false, in("= alpha"): false,
		"/backlog?project=beta&group=": true, "/backlog?group=": true, in("in (alpha, beta)"): true} {
		page := string(admin.want(t, "GET", path+"cf_env", nil, 200))
		if strings.Contains(page, `data-group-mode="cf_env"`) != offered {
			t.Errorf("%s: offered %v, want %v", path, !offered, offered)
		}
		if !strings.Contains(page, `data-group-mode="cf_buddy"`) {
			t.Errorf("%s: the other field is gone", path)
		}
	}
	admin.want(t, "PUT", "/api/v1/field-config?project=alpha", map[string]any{"fields": []any{}}, 200)

	admin.want(t, "DELETE", "/api/v1/fields/cf_env", nil, 200)
	for _, p := range pages {
		page := string(admin.want(t, "GET", p+"cf_env", nil, 200))
		if len(groupKeysOf([]byte(page))) != 0 || strings.Contains(page, `data-group-mode="cf_env"`) || !strings.Contains(page, `data-group-current="none"`) {
			t.Errorf("%s: an archived field still groups", p)
		}
	}
	admin.want(t, "DELETE", "/api/v1/fields/cf_buddy", nil, 200)
	for _, p := range pages {
		if page := string(admin.want(t, "GET", p+"none", nil, 200)); strings.Contains(page, "grp-own") {
			t.Errorf("%s: a text field changes the switch", p)
		}
	}
}
