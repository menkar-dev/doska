package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

var scardRe = regexp.MustCompile(`<li class="scard" data-id="(\d+)"`)

func boardOrder(t *testing.T, s *sess, project string) string {
	t.Helper()
	page := string(s.want(t, "GET", "/?project="+project, nil, 200))
	var ids []string
	for _, m := range scardRe.FindAllStringSubmatch(page, -1) {
		ids = append(ids, m[1])
	}
	return strings.Join(ids, " ")
}

func ids(v ...int64) string {
	out := make([]string, len(v))
	for i, x := range v {
		out[i] = strconv.FormatInt(x, 10)
	}
	return strings.Join(out, " ")
}

func TestSimpleColumnCardsKeepTheOrderMadeByHand(t *testing.T) {
	_, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	move := func(id int64, body map[string]any, code int) []byte {
		return admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/move", id), body, code)
	}
	// every column, not only the backlog one, and the priority does not reorder
	for _, status := range []string{"todo", "in_progress", "done", "cancelled"} {
		a, _ := made(t, admin, map[string]any{"project": "fair", "status": status})
		b, _ := made(t, admin, map[string]any{"project": "fair", "status": status, "priority": "P0"})
		c, _ := made(t, admin, map[string]any{"project": "fair", "status": status})
		if got := boardOrder(t, admin, "fair"); !strings.Contains(got, ids(a, b, c)) {
			t.Fatalf("%s: new cards at the end: %s, want %s", status, got, ids(a, b, c))
		}
		move(c, map[string]any{"before": a}, 200)
		move(a, map[string]any{"after": b}, 200)
		if got := boardOrder(t, admin, "fair"); !strings.Contains(got, ids(c, b, a)) {
			t.Fatalf("%s: order %s, want %s", status, got, ids(c, b, a))
		}
	}
	todo, _ := made(t, admin, map[string]any{"project": "fair"})
	doing, _ := made(t, admin, map[string]any{"project": "fair", "status": "in_progress"})
	move(doing, map[string]any{"before": todo}, 400)

	// a full project orders its backlog only
	a, _ := made(t, admin, map[string]any{"project": "infra"})
	b, _ := made(t, admin, map[string]any{"project": "infra"})
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", a), map[string]any{"status": "ready"}, 200)
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", b), map[string]any{"status": "ready"}, 200)
	move(b, map[string]any{"before": a}, 400)
}

func signedIn(t *testing.T, srv *httptest.Server, admin *sess, name, role string) *sess {
	t.Helper()
	var u struct{ ID int64 }
	out := admin.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "password": name + "-password-1"}, 201)
	if err := json.Unmarshal(out, &u); err != nil {
		t.Fatal(err)
	}
	setRole(t, admin, "fair", u.ID, role)
	return mustLogin(t, srv, name, name+"-password-1")
}

func TestSimpleBoardControlsFollowTheRights(t *testing.T) {
	srv, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	const evil = `<img src=x onerror=alert(1)>`
	admin.want(t, "POST", "/api/v1/projects/fair/columns", map[string]any{"label": evil}, 201)
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"project": "fair", "title": evil}, 201)

	page := func(s *sess) string { return string(s.want(t, "GET", "/?project=fair", nil, 200)) }
	for _, c := range []struct {
		name                string
		page                string
		columns, add, order bool
	}{
		{"administrator", page(admin), true, true, true},
		{"developer", page(signedIn(t, srv, admin, "member", "developer")), false, true, true},
		{"viewer", page(signedIn(t, srv, admin, "reader", "viewer")), false, false, false},
	} {
		for what, want := range map[string]bool{"data-col-menu": c.columns, "data-add-column": c.columns, "data-col-head": c.columns,
			"data-col-pop": c.columns, "data-add-here": c.add, `draggable="true"`: c.order} {
			if got := strings.Contains(c.page, what); got != want {
				t.Errorf("%s: %s present %v, want %v", c.name, what, got, want)
			}
		}
		if strings.Contains(c.page, evil) {
			t.Errorf("%s: a name reaches the page as markup", c.name)
		}
		if !strings.Contains(c.page, `class="top s"`) || !strings.Contains(c.page, "data-simple") {
			t.Errorf("%s: not the simple board", c.name)
		}
	}
	full := string(admin.want(t, "GET", "/?project=infra", nil, 200))
	if strings.Contains(full, "data-simple") || strings.Contains(full, `class="top s"`) || !strings.Contains(full, `id="board-filters"`) {
		t.Error("the board of a full project changed")
	}
}

// the full board's filter form sends its fields along with the chosen project
func TestSimpleBoardIgnoresTheFiltersOfTheFullBoard(t *testing.T) {
	_, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	a, _ := made(t, admin, map[string]any{"project": "fair"})
	b, _ := made(t, admin, map[string]any{"project": "fair", "status": "done"})
	for _, extra := range []string{"jql=" + url.QueryEscape("priority = P0"), "jql=%28", "assignee=nobody", "tag=nothing", "type=bug", "blocked=1", "fix_version=9", "qf=1"} {
		if got := boardOrder(t, admin, "fair&"+extra); got != ids(a, b) {
			t.Errorf("%s: cards %q, want %q", extra, got, ids(a, b))
		}
	}
}

func TestSimpleBoardOfAnArchivedProjectOffersNoColumnActions(t *testing.T) {
	_, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	admin.want(t, "POST", "/api/v1/projects/fair/archive", map[string]any{"confirm": true}, 200)
	page := string(admin.want(t, "GET", "/?project=fair&archived_projects=1", nil, 200))
	if !strings.Contains(page, "data-simple") {
		t.Fatal("not the simple board")
	}
	for _, what := range []string{"data-col-menu", "data-add-column", "data-col-head", "data-col-pop", "dlg-column"} {
		if strings.Contains(page, what) {
			t.Errorf("%s is offered", what)
		}
	}
}

func TestSimpleBoardCardFace(t *testing.T) {
	_, st, admin := simpleBoard(t)
	files, err := store.NewFiles(t.TempDir(), 1024, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Files = files
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	id, _ := made(t, admin, map[string]any{"project": "fair", "status": "in_progress", "assignee": "scout"})
	other, _ := made(t, admin, map[string]any{"project": "fair"})
	issue := fmt.Sprintf("/api/v1/issues/%d", id)
	var gone struct{ ID int64 }
	for range 2 {
		admin.want(t, "POST", issue+"/comments", map[string]any{"text": "fine"}, 201)
	}
	if err := json.Unmarshal(admin.want(t, "POST", issue+"/comments", map[string]any{"text": "oops"}, 201), &gone); err != nil {
		t.Fatal(err)
	}
	admin.want(t, "DELETE", fmt.Sprintf("/api/v1/comments/%d", gone.ID), nil, 200)
	req, _ := http.NewRequest("POST", admin.srv.URL+issue+"/attachments", strings.NewReader("data"))
	req.Header.Set("X-Filename", "a.txt")
	req.AddCookie(admin.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("attach: %v %v", err, resp)
	}
	resp.Body.Close()

	page := string(admin.want(t, "GET", "/?project=fair&q=", nil, 200))
	card := func(id int64) string {
		_, rest, _ := strings.Cut(page, fmt.Sprintf(`<li class="scard" data-id="%d"`, id))
		out, _, _ := strings.Cut(rest, "</li>")
		return out
	}
	for what, want := range map[string]string{"data-comments": "2", "data-files": "1"} {
		if m := regexp.MustCompile(`<span ` + what + `[^>]*><svg.*?</svg>(\d+)</span>`).FindStringSubmatch(strings.ReplaceAll(card(id), "\n", "")); m == nil || m[1] != want {
			t.Errorf("%s: %v, want %s", what, m, want)
		}
		if strings.Contains(card(other), what) {
			t.Errorf("%s on a card without any", what)
		}
	}
	// an agent's card says it is being worked on only while a run is on
	if strings.Contains(card(id), `class="work"`) {
		t.Error("working without a run")
	}
	if !strings.Contains(page, `class="avas" role="group"`) && strings.Contains(page, `class="avas"`) {
		t.Error("a label on a plain span")
	}
	if strings.Contains(page, `class="top s finding"`) {
		t.Error("the search is open without a query")
	}
	if found := string(admin.want(t, "GET", "/?project=fair&q=zzz", nil, 200)); !strings.Contains(found, `class="top s finding"`) {
		t.Error("the search that filters the board is not shown")
	}
}
