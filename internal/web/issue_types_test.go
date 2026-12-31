package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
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

const spikeIcon = `<path d="M3 11 7 3l4 8z" fill="#fff"/>`

func TestNewIssueType(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/v1/issue-types", map[string]any{"name": "Spike", "color": "#aa5500", "icon": spikeIcon, "aliases": []string{"Research"}}, 201)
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
	for _, icon := range []string{`<script>x</script>`, `<path d="M0" onload="x"/>`, `<path fill="url(#a)"/>`, `<circle r="1"/></svg>`} {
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
	call(t, srv, "PUT", "/api/v1/projects/infra/issue-types", map[string]any{"types": []string{}}, 200)
	newIssueOf(t, srv, map[string]any{"title": "again", "type": "bug"})
}
