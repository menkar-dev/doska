package web

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

type issueRef struct {
	ID   int64  `json:"id"`
	Key  string `json:"key"`
	Type string `json:"type"`
}

func newIssueOf(t *testing.T, srv *httptest.Server, body map[string]any) issueRef {
	t.Helper()
	body["project"], body["author"] = "infra", "owner"
	var out issueRef
	if err := json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", body, 201), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func pageOfServer(t *testing.T, srv *httptest.Server, path string) string {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("GET %s: %d", path, res.StatusCode)
	}
	return string(body)
}

func wantRefusal(t *testing.T, body []byte, words ...string) {
	t.Helper()
	var out struct{ Error string }
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	for _, w := range words {
		if !strings.Contains(out.Error, w) {
			t.Errorf("отказ %q без %q", out.Error, w)
		}
	}
}

// addTypes puts types into the set of a project.
func addTypes(t *testing.T, srv *httptest.Server, project string, types ...string) {
	t.Helper()
	path := "/api/v1/projects/" + project + "/issue-types"
	var set struct{ Types []string }
	store.Must(t, json.Unmarshal(call(t, srv, "GET", path, nil, 200), &set))
	call(t, srv, "PUT", path, map[string]any{"types": append(set.Types, types...)}, 200)
}

type typeRow struct {
	Key      string
	Projects []string
	Issues   int
	Archived bool
}

func typeOf(t *testing.T, srv *httptest.Server, key string) typeRow {
	t.Helper()
	var list []typeRow
	store.Must(t, json.Unmarshal(call(t, srv, "GET", "/api/v1/issue-types", nil, 200), &list))
	for _, v := range list {
		if v.Key == key {
			return v
		}
	}
	t.Fatalf("no type %s", key)
	return typeRow{}
}

var spikeIcon = issue.Pictograms[5].Body

func TestNewIssueType(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Spike", "color": "#aa5500", "icon": spikeIcon, "aliases": []string{"Research"}}, 201)
	// a new type is in no project until it is added there
	if got := typeOf(t, srv, "spike").Projects; len(got) != 0 {
		t.Errorf("a new type is in %v", got)
	}
	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "x", "project": "infra", "type": "spike"}, 400), "Spike", "task, bug, story, epic, subtask")
	addTypes(t, srv, "infra", "spike")
	spike := newIssueOf(t, srv, map[string]any{"title": "a", "type": "research"})
	if spike.Type != "spike" {
		t.Fatalf("type %q", spike.Type)
	}
	task := newIssueOf(t, srv, map[string]any{"title": "b"})
	call(t, srv, "PATCH", "/api/v1/issues/"+task.Key, map[string]any{"type": "Spike", "author": "owner"}, 200)
	call(t, srv, "PATCH", "/api/v1/issues/"+task.Key, map[string]any{"type": "task", "author": "owner"}, 200)
	call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []string{task.Key}, "type": "spike", "author": "owner"}, 200)
	found := string(call(t, srv, "GET", "/api/v1/search?jql=type+%3D+spike", nil, 200))
	if !strings.Contains(found, spike.Key) || !strings.Contains(found, task.Key) {
		t.Errorf("JQL: %s", found)
	}
	call(t, srv, "GET", "/api/v1/issues?type=spike", nil, 200)
	for _, path := range []string{"/browse/" + spike.Key, "/search?jql=project+%3D+infra"} {
		if page := pageOfServer(t, srv, path); !strings.Contains(page, spikeIcon) || !strings.Contains(page, "#aa5500") {
			t.Errorf("%s без значка типа: %v", path, regexp.MustCompile(`class="ti ti-[^"]*"`).FindAllString(page, -1))
		}
	}
	if h := string(call(t, srv, "GET", "/api/v1/issues/"+task.Key+"/events", nil, 200)); !strings.Contains(h, "Spike") {
		t.Errorf("история без имени типа: %s", h)
	}
	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "x", "project": "infra", "type": "nope"}, 400), "spike")

	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "spike"}, 409)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Other", "aliases": []string{"баг"}}, 409)
	for _, icon := range []string{`<script>x</script>`, `<path d="M0" onload="x"/>`, `<path fill="url(#a)"/>`, `<circle r="1"/></svg>`, `<path d="M0"></svg>`, `<path></div>`, `<g:path></path>`} {
		call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Bad", "icon": icon}, 400)
	}
	call(t, srv, "DELETE", "/api/v1/issue-types/spike", nil, 409)
	call(t, srv, "PATCH", "/api/v1/issue-types/spike", map[string]any{"level": 2}, 409)
	call(t, srv, "PATCH", "/api/v1/issue-types/spike", map[string]any{"name": "Probe"}, 200)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Gone"}, 201)
	call(t, srv, "DELETE", "/api/v1/issue-types/gone", nil, 200)
}

func TestSecondTopTypeIsAnEpic(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Initiative", "level": 2}, 201)
	addTypes(t, srv, "infra", "initiative")
	top := newIssueOf(t, srv, map[string]any{"title": "Big one", "type": "initiative"})
	other := newIssueOf(t, srv, map[string]any{"title": "other", "type": "epic"})
	kid := newIssueOf(t, srv, map[string]any{"title": "kid", "parent": top.ID})
	if kid.Type != "task" {
		t.Errorf("the default under it is %q", kid.Type)
	}
	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "s", "project": "infra", "type": "subtask", "parent": top.ID}, 400), "Initiative", "Subtask")
	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues/"+top.Key+"/links", map[string]any{"type": "subtask_of", "to": other.ID}, 400), "Initiative")

	if rm := string(call(t, srv, "GET", "/api/v1/roadmap?project=infra", nil, 200)); !strings.Contains(rm, "Big one") {
		t.Errorf("roadmap: %s", rm)
	}
	var status struct {
		Epics []struct{ Name string } `json:"epics"`
	}
	raw := call(t, srv, "GET", "/api/v1/status?project=infra", nil, 200)
	if err := json.Unmarshal(raw, &status); err != nil || !strings.Contains(string(raw), "Big one") {
		t.Errorf("status: %v %s", err, raw)
	}
	call(t, srv, "PATCH", "/api/v1/issues/"+kid.Key, map[string]any{"status": "in_progress", "author": "owner"}, 200)
	for _, path := range []string{"/?project=infra&lanes=epic", "/search?jql=project+%3D+infra&group=epic"} {
		if page := pageOfServer(t, srv, path); !strings.Contains(page, "e"+strconv.FormatInt(top.ID, 10)) {
			t.Errorf("%s: no lane of the initiative: %v", path, regexp.MustCompile(`data-group="[^"]*"|data-lane="[^"]*"`).FindAllString(page, -1))
		}
	}
	// the parent of a standard issue is picked among both top types
	page := pageOfServer(t, srv, "/browse/"+kid.Key)
	if !strings.Contains(page, `data-value="`+strconv.FormatInt(other.ID, 10)+`"`) {
		t.Error("no epic among the parents")
	}
	if !strings.Contains(page, `data-top-types="epic initiative"`) {
		t.Error("the scripts do not know the top types")
	}
}

func TestProjectTypeSet(t *testing.T) {
	srv := newTestServer(t)
	bug := newIssueOf(t, srv, map[string]any{"title": "old bug", "type": "bug"})
	call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{"story", "task"}, "default": "story"}, 200)
	if got := newIssueOf(t, srv, map[string]any{"title": "n"}); got.Type != "story" {
		t.Errorf("default %q", got.Type)
	}
	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "x", "project": "infra", "type": "bug"}, 400), "infra", "Bug", "task, story")
	call(t, srv, "PATCH", "/api/v1/issues/"+bug.Key, map[string]any{"title": "still edited", "type": "bug", "author": "owner"}, 200)
	task := newIssueOf(t, srv, map[string]any{"title": "t", "type": "task"})
	call(t, srv, "PATCH", "/api/v1/issues/"+task.Key, map[string]any{"type": "bug", "author": "owner"}, 400)
	call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []string{task.Key}, "type": "bug", "author": "owner"}, 400)

	call(t, srv, "POST", "/api/v1/projects", map[string]any{"key": "other", "author": "owner"}, 201)
	var moved issueRef
	json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "m", "project": "other", "type": "epic"}, 201), &moved)
	call(t, srv, "PATCH", "/api/v1/issues/"+moved.Key, map[string]any{"project": "infra", "author": "owner"}, 400)

	call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{"task"}, "default": "bug"}, 400)
	call(t, srv, "DELETE", "/api/v1/issue-types/story", nil, 409)
	if page := pageOfServer(t, srv, "/?project=infra"); !strings.Contains(page, `data-sets="{&#34;infra&#34;`) {
		t.Error("the create form does not know the set")
	}
	if rm := pageOfServer(t, srv, "/roadmap?project=infra"); strings.Contains(rm, `data-type="epic"`) {
		t.Error("new epic offered in a project without epics")
	}
	wantRefusal(t, call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{}}, 400), "at least one")
	wantRefusal(t, call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{"bug"}}, 400), "default", "Story")
	call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{"bug", "story"}}, 200)
	if got := string(call(t, srv, "GET", "/api/v1/projects/infra/issue-types", nil, 200)); !strings.Contains(got, `"default":"story"`) {
		t.Errorf("the default is not kept: %s", got)
	}
	if got := typeOf(t, srv, "bug"); !slices.Equal(got.Projects, []string{"infra", "other"}) || got.Issues != 1 {
		t.Errorf("bug: %+v", got)
	}
}

func TestArchivedIssueType(t *testing.T) {
	srv := newTestServer(t)
	old := newIssueOf(t, srv, map[string]any{"title": "old", "type": "bug"})
	call(t, srv, "PATCH", "/api/v1/issue-types/task", map[string]any{"archived": true}, 409)
	call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"archived": true}, 200)
	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "x", "project": "infra", "type": "bug"}, 400), "Bug", "archived")
	call(t, srv, "PATCH", "/api/v1/issues/"+old.Key, map[string]any{"title": "still edited", "type": "bug", "author": "owner"}, 200)
	call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{"bug"}, "default": "bug"}, 400)
	if page := pageOfServer(t, srv, "/?project=infra"); strings.Contains(page, `<option value="bug" data-level`) {
		t.Error("the create form offers an archived type")
	}
	if got := typeOf(t, srv, "bug"); !got.Archived {
		t.Errorf("list: %+v", got)
	}
	call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"archived": false}, 200)
	newIssueOf(t, srv, map[string]any{"title": "back", "type": "bug"})
}

func TestFieldsOfATypeAddedToAProject(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/v1/projects", map[string]any{"key": "other", "author": "owner"}, 201)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Spike"}, 201)
	addTypes(t, srv, "infra", "spike")
	addTypes(t, srv, "other", "spike")
	call(t, srv, "POST", "/api/v1/fields", map[string]any{"name": "Stand", "type": "text", "projects": []string{"infra"}}, 201)
	call(t, srv, "PUT", "/api/v1/field-config?project=infra&type=spike", map[string]any{"fields": []any{map[string]any{"key": "cf_stand", "on_view": true, "on_create": true, "required": true}}}, 200)

	wantRefusal(t, call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "s", "project": "infra", "type": "spike"}, 400), "Stand")
	newIssueOf(t, srv, map[string]any{"title": "s", "type": "spike", "fields": map[string]any{"cf_stand": "a"}})
	newIssueOf(t, srv, map[string]any{"title": "t", "type": "task"})
	// the field is not of the other project, whatever the type
	call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "o", "project": "other", "type": "spike"}, 201)
	call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "o", "project": "other", "type": "spike", "fields": map[string]any{"cf_stand": "a"}}, 400)
}

func TestTypeWritesAnswerTheRow(t *testing.T) {
	srv := newTestServer(t)
	if got := string(call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"color": "#aa5500"}, 200)); !strings.Contains(got, `"projects":["infra"]`) {
		t.Errorf("PATCH: %s", got)
	}
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Old", "archived": true}, 201)
	if !typeOf(t, srv, "old").Archived {
		t.Error("POST dropped archived")
	}

	// the set of an archived project cannot be changed, so it holds nothing
	call(t, srv, "POST", "/api/v1/projects", map[string]any{"key": "gone", "author": "owner"}, 201)
	call(t, srv, "PUT", "/api/v1/projects/gone/issue-types", map[string]any{"types": []string{"bug"}, "default": "bug"}, 200)
	call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"archived": true}, 409)
	call(t, srv, "POST", "/api/v1/projects/gone/archive", map[string]any{"author": "owner"}, 200)
	call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"archived": true}, 200)
}

func TestImportIntoANewProjectOffersItsTypes(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Spike"}, 201)
	code, out := (importCall{path: "/api/v1/imports/analyze", options: importOptions("fresh"), data: []byte("Summary,Issue Type\nFirst,Spike\n")}).do(t, srv)
	if code != 200 || !strings.Contains(string(out), `"task"`) || strings.Contains(string(out), `"spike"`) {
		t.Errorf("a type the new project will not have is offered: %d %s", code, out)
	}
}

func TestEditorKnowsTheTypesOfTheBoard(t *testing.T) {
	e := newExtEnv(t)
	e.owner.want(t, "POST", "/api/v1/issue-types", map[string]any{"name": "Spike"}, 201)
	files := map[string]any{"files": []edFile{
		{"manifest.json", `{"id":"note","name":"Note","version":"1.0.0","api":1,"points":["validate"]}`},
		{"main.lua", `doska.validate "spikes" { event = "create", type = "spike", need = { assignee = true }, say = "who?" }`},
		{"tests/rule.lua", edCase},
	}}
	if got := string(e.owner.want(t, "POST", "/api/v1/extensions/check", files, 200)); strings.TrimSpace(got) != `{"problems":[]}` {
		t.Errorf("check: %s", got)
	}
	if got := string(e.owner.want(t, "POST", "/api/v1/extensions/test", files, 200)); strings.Contains(got, `"problem"`) {
		t.Errorf("tests: %s", got)
	}
}

func TestTypeOrderKeyAndIcon(t *testing.T) {
	srv := newTestServer(t)
	// a key is made of a name in Russian letters; a name that gives none gets a number
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Разведка", "icon": "flask"}, 201)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Разведка"}, 409)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "研究"}, 201)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Клиент ждёт"}, 201)
	typeOf(t, srv, "razvedka")
	typeOf(t, srv, "type_1")
	typeOf(t, srv, "klient_zhdet")
	addTypes(t, srv, "infra", "razvedka", "klient_zhdet")
	found := newIssueOf(t, srv, map[string]any{"title": "a", "type": "Разведка"})
	bug := newIssueOf(t, srv, map[string]any{"title": "b", "type": "bug"})
	search := func(jql, want, not string) {
		out := string(call(t, srv, "GET", "/api/v1/search?jql="+url.QueryEscape(jql), nil, 200))
		if !strings.Contains(out, `"`+want+`"`) || strings.Contains(out, `"`+not+`"`) {
			t.Errorf("JQL %s: %s", jql, out)
		}
	}
	for _, jql := range []string{"type = Разведка", "type = разведка", `type IN ("Клиент ждёт", Разведка)`} {
		search(jql, found.Key, bug.Key)
	}
	search("type = Баг", bug.Key, found.Key)
	// a renamed type is still found by the name it had, which no other type takes
	call(t, srv, "PATCH", "/api/v1/issue-types/razvedka", map[string]any{"name": "Поиск фактов"}, 200)
	search("type = Разведка", found.Key, bug.Key)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "разведка"}, 409)
	// a built-in type renamed back to its name in any language is translated again
	call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"name": "Дефект"}, 200)
	call(t, srv, "PATCH", "/api/v1/issue-types/bug", map[string]any{"name": "Баг"}, 200)
	if out := string(call(t, srv, "GET", "/api/v1/issue-types", nil, 200)); !strings.Contains(out, `"name":"Bug"`) {
		t.Errorf("built-in name: %s", out)
	}
	if out := string(call(t, srv, "GET", "/api/v1/jql/suggest?q="+url.QueryEscape("type = Разв"), nil, 200)); !strings.Contains(out, "razvedka") {
		t.Errorf("suggest by name: %s", out)
	}
	call(t, srv, "PATCH", "/api/v1/issue-types/razvedka", map[string]any{"icon": "star"}, 200)
	call(t, srv, "PATCH", "/api/v1/issue-types/razvedka", map[string]any{"icon": `<circle cx="1" cy="1" r="1"/>`}, 400)
	call(t, srv, "PUT", "/api/v1/issue-types/order", map[string]any{"keys": []string{"type_1", "bug"}}, 200)
	var list []typeRow
	store.Must(t, json.Unmarshal(call(t, srv, "GET", "/api/v1/issue-types", nil, 200), &list))
	if got := []string{list[0].Key, list[1].Key, list[2].Key}; !slices.Equal(got, []string{"type_1", "bug", "task"}) {
		t.Errorf("order: %v", got)
	}
	call(t, srv, "PUT", "/api/v1/issue-types/order", map[string]any{"keys": []string{"nope"}}, 404)

	seen := map[string]bool{}
	for _, p := range issue.Pictograms {
		var svg struct {
			XMLName xml.Name
		}
		if err := xml.Unmarshal([]byte("<svg>"+p.Body+"</svg>"), &svg); err != nil || seen[p.Key] || seen[p.Body] {
			t.Errorf("pictogram %s: %v", p.Key, err)
		}
		seen[p.Key], seen[p.Body] = true, true
	}
}

func TestTypeSettingsRights(t *testing.T) {
	srv, st := usersServer(t, "alpha", "hidden")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	id, mia := newUser(t, admin, "mia")
	other, _ := newUser(t, admin, "pat")
	store.Must(t, st.SetMember(context.Background(), "alpha", id.ID, store.RoleEditor))
	store.Must(t, st.SetMember(context.Background(), "hidden", other.ID, store.RoleEditor))
	mia.want(t, "POST", "/api/v1/issue-types", map[string]any{"name": "Mine"}, 403)
	mia.want(t, "PATCH", "/api/v1/issue-types/task", map[string]any{"name": "Mine"}, 403)
	mia.want(t, "PUT", "/api/v1/issue-types/order", map[string]any{"keys": []string{"bug"}}, 403)
	mia.want(t, "GET", "/settings/workspace", nil, 403)
	mia.want(t, "PUT", "/api/v1/projects/alpha/issue-types", map[string]any{"types": []string{"task"}}, 403)
	if out := string(mia.want(t, "GET", "/api/v1/issue-types", nil, 200)); !strings.Contains(out, `"alpha"`) || strings.Contains(out, `"hidden"`) {
		t.Errorf("projects of the types: %s", out)
	}
}
