package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

type qfItem struct {
	ID                     int64
	Name, JQL, Description string
	Position               int
}

func qfList(t *testing.T, b []byte) []qfItem {
	t.Helper()
	var p struct{ Items []qfItem }
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("фильтры: %v %s", err, b)
	}
	return p.Items
}

func qfNames(items []qfItem) []string {
	out := []string{}
	for _, f := range items {
		out = append(out, f.Name)
	}
	return out
}

func qfIDs(t *testing.T, items []qfItem, name string) string {
	t.Helper()
	for _, f := range items {
		if f.Name == name {
			return fmt.Sprint(f.ID)
		}
	}
	t.Fatalf("нет фильтра %q: %v", name, items)
	return ""
}

var qfCardTitle = regexp.MustCompile(`<a class="title" href="[^"]*">([^<]*)</a>`)

func qfCards(page string) []string {
	out := []string{}
	for _, m := range qfCardTitle.FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return out
}

func qfGet(t *testing.T, srv *httptest.Server, path string) string {
	t.Helper()
	return string(call(t, srv, "GET", path, nil, 200))
}

func TestQuickFilterCrud(t *testing.T) {
	st, srv := checklistBoard(t)
	list := func() []qfItem {
		return qfList(t, call(t, srv, "GET", "/api/v1/quick-filters?project=alpha", nil, 200))
	}
	if got := qfNames(list()); !slices.Equal(got, []string{"Bugs", "Blocked", "P0-P1"}) {
		t.Fatalf("примеры нового проекта: %v", got)
	}
	call(t, srv, "DELETE", "/api/v1/quick-filters/"+qfIDs(t, list(), "Blocked")+"?author=t", nil, 200)
	if got := qfNames(list()); !slices.Equal(got, []string{"Bugs", "P0-P1"}) {
		t.Fatalf("удалённый пример: %v", got)
	}
	post := func(body map[string]any, code int) []byte {
		body["author"] = "t"
		return call(t, srv, "POST", "/api/v1/quick-filters", body, code)
	}
	for _, bad := range []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"project": "alpha", "name": "x", "jql": "nope = 1"}, 400},
		{map[string]any{"project": "alpha", "name": "x", "jql": "type = bug ORDER BY priority"}, 400},
		{map[string]any{"project": "alpha", "name": "x", "jql": " "}, 400},
		{map[string]any{"project": "alpha", "name": "", "jql": "type = bug"}, 400},
		{map[string]any{"project": "alpha", "name": strings.Repeat("я", 41), "jql": "type = bug"}, 400},
		{map[string]any{"project": "alpha", "name": "bugs", "jql": "type = bug"}, 409},
		{map[string]any{"project": "nope", "name": "x", "jql": "type = bug"}, 404},
	} {
		post(bad.body, bad.code)
	}
	var made qfItem
	if err := json.Unmarshal(post(map[string]any{"project": "alpha", "name": "Stories", "jql": "type = story", "description": "d", "position": 0}, 201), &made); err != nil {
		t.Fatal(err)
	}
	if got := qfNames(list()); !slices.Equal(got, []string{"Stories", "Bugs", "P0-P1"}) {
		t.Fatalf("порядок: %v", got)
	}
	path := fmt.Sprintf("/api/v1/quick-filters/%d", made.ID)
	call(t, srv, "PATCH", path, map[string]any{"position": 2, "name": "Story", "author": "t"}, 200)
	call(t, srv, "PATCH", path, map[string]any{"name": "Bugs"}, 409)
	call(t, srv, "PATCH", "/api/v1/quick-filters/999", map[string]any{"name": "z"}, 404)
	items := list()
	if got := qfNames(items); !slices.Equal(got, []string{"Bugs", "P0-P1", "Story"}) || items[2].Position != 2 || items[2].Description != "d" {
		t.Fatalf("после правки: %+v", items)
	}
	// номера не переиспользуются: ссылка на удалённый не включит другой
	call(t, srv, "DELETE", path+"?author=t", nil, 200)
	var again qfItem
	_ = json.Unmarshal(post(map[string]any{"project": "alpha", "name": "Next", "jql": "type = story"}, 201), &again)
	if again.ID <= made.ID {
		t.Fatalf("номер переиспользован: %d после %d", again.ID, made.ID)
	}
	ctx := context.Background()
	if err := st.DeleteProject(ctx, "alpha", 0, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "alpha", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if got := qfNames(list()); !slices.Equal(got, []string{"Bugs", "Blocked", "P0-P1"}) {
		t.Fatalf("фильтры пережили удаление проекта: %v", got)
	}
}

func TestQuickFilterBoard(t *testing.T) {
	_, srv := checklistBoard(t)
	call(t, srv, "POST", "/api/v1/quick-filters", map[string]any{"name": "Wide", "jql": "priority = P0", "author": "t"}, 201)
	var keys []string
	add := func(project, title, typ, prio string) {
		var made struct{ Key string }
		_ = json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", map[string]any{"project": project, "title": title, "type": typ, "priority": prio, "author": "t"}, 201), &made)
		keys = append(keys, made.Key)
	}
	add("alpha", "one-bug", "bug", "P0")
	add("alpha", "two-bug", "bug", "P2")
	add("alpha", "three-task", "task", "P0")
	for _, k := range keys {
		call(t, srv, "PATCH", "/api/v1/issues/"+k, map[string]any{"status": "in_progress", "assignee": "owner", "author": "t"}, 200)
	}
	var wf struct {
		ID          int64            `json:"id"`
		Name        string           `json:"name"`
		Statuses    []map[string]any `json:"statuses"`
		Transitions []map[string]any `json:"transitions"`
	}
	if err := json.Unmarshal(call(t, srv, "GET", "/api/v1/workflows/1", nil, 200), &wf); err != nil {
		t.Fatal(err)
	}
	for _, s := range wf.Statuses {
		if s["key"] == "in_progress" {
			s["wip"] = 2
		}
	}
	call(t, srv, "PUT", "/api/v1/workflows/1", map[string]any{"name": wf.Name, "statuses": wf.Statuses, "transitions": wf.Transitions, "author": "t"}, 200)

	items := qfList(t, call(t, srv, "GET", "/api/v1/quick-filters?project=alpha", nil, 200))
	bugs, urgent := qfIDs(t, items, "Bugs"), qfIDs(t, items, "P0-P1")
	all := []string{"one-bug", "three-task", "two-bug"}
	base := "/?project=alpha&sprint="
	for query, want := range map[string][]string{
		"":                                     all,
		"&qf=" + bugs:                          {"one-bug", "two-bug"},
		"&qf=" + bugs + "," + urgent:           {"one-bug"},
		"&qf=" + bugs + "&jql=priority+%3D+P2": {"two-bug"},
		"&qf=mine,recent":                      all,
		"&qf=created":                          nil,
		"&qf=999,nope":                         all,
	} {
		if got := qfCards(qfGet(t, srv, base+query)); !slices.Equal(got, want) {
			t.Errorf("%q: %v, ждали %v", query, got, want)
		}
	}
	page := qfGet(t, srv, base+"&qf="+bugs+","+urgent)
	for _, want := range []string{"1 of 3, limit 2", `class="colh over filtered"`, `data-qf-id="` + bugs + `" aria-pressed="true"`,
		`name="qf" value="` + bugs + "," + urgent + `"`, `data-jql="project = &#34;alpha&#34; AND (type = bug) AND (priority in (P0, P1))"`,
		`href="/settings/projects/alpha#quick"`, "data-qf-reset"} {
		if !strings.Contains(page, want) {
			t.Errorf("на доске нет %q", want)
		}
	}
	if plain := qfGet(t, srv, base); !strings.Contains(plain, ">3 / 2<") || strings.Contains(plain, "data-qf-reset") {
		t.Error("без фильтров счётчик прежний и сбрасывать нечего")
	}
	// ничего не подошло
	if empty := qfGet(t, srv, base+"&qf="+bugs+"&jql=type+%3D+story"); !strings.Contains(empty, "No cards match the quick filters.") || !strings.Contains(empty, "0 of 3, limit 2") {
		t.Error("пустой результат не назван")
	}
	// свой фильтр проекта не уезжает в другой проект и на общую доску; общий остаётся везде
	for _, path := range []string{"/?project=beta&sprint=&qf=" + bugs, "/?sprint=&qf=" + bugs} {
		p := qfGet(t, srv, path)
		if strings.Contains(p, `data-qf-id="`+bugs+`"`) || strings.Contains(p, `name="qf"`) {
			t.Errorf("%s: фильтр чужого проекта применён", path)
		}
		if !strings.Contains(p, ">Wide</button>") || !strings.Contains(p, ">Only my issues</button>") {
			t.Errorf("%s: нет встроенных и общих", path)
		}
	}
	// the two pinned filters stand after "Filters", the others are inside it
	_, body := do(t, "GET", srv.URL+"/?project=alpha", "")
	popup := strings.Index(body, `class="menu yt-filters"`)
	for name, outside := range map[string]bool{">Only my issues</button>": true, ">Waiting for me</button>": true, ">Created by me</button>": false, ">Wide</button>": false} {
		if at := strings.Index(body, name); at < 0 || (at > strings.Index(body[popup:], "</details>")+popup) != outside {
			t.Errorf("%s: at %d, the popup at %d", name, at, popup)
		}
	}
	// "Waiting for me" is what the dashboard calls so: the statuses that wait for the owner
	add("alpha", "asks-the-owner", "task", "P2")
	call(t, srv, "PATCH", "/api/v1/issues/"+keys[len(keys)-1], map[string]any{"status": "waiting_owner", "author": "t"}, 200)
	if got := qfCards(qfGet(t, srv, base+"&qf=waiting")); !slices.Equal(got, []string{"asks-the-owner"}) {
		t.Errorf("waiting for me: %v", got)
	}
}

func TestQuickFilterVisibility(t *testing.T) {
	w := zqSeed(t, true)
	mk := func(project, name, jql string) int64 {
		var f qfItem
		b := w.admin.want(t, "POST", "/api/v1/quick-filters", map[string]any{"project": project, "name": name, "jql": jql, "author": "seed"}, 201)
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	mk("", "w-mixed", "status in (zqstate, in_progress)")
	mk("", "w-hidden", "status = zqstate")
	mk("", "w-text", "text ~ zqsecret")
	mk("", "w-ver", "fixVersion = zqver")
	mk("", "w-plain", "type = bug")
	mk("infra", "p-text", "text ~ infra")
	mk("infra", "p-ver", "fixVersion = zqver")
	hidden := mk("zqhid", "zq-own", "type = bug")

	b := w.member.want(t, "GET", "/api/v1/quick-filters", nil, 200)
	if got := qfNames(qfList(t, b)); !slices.Equal(got, []string{"w-mixed", "w-plain"}) || strings.Contains(string(b), "zq") {
		t.Errorf("общие участнику: %s", b)
	}
	b = w.member.want(t, "GET", "/api/v1/quick-filters?project=infra", nil, 200)
	if got := qfNames(qfList(t, b)); !slices.Contains(got, "p-text") || slices.Contains(got, "p-ver") {
		t.Errorf("проектные участнику: %v", got)
	}
	w.member.want(t, "GET", "/api/v1/quick-filters?project=zqhid", nil, 404)
	w.member.want(t, "GET", "/?project=zqhid", nil, 404)
	page := string(w.member.want(t, "GET", fmt.Sprintf("/?project=infra&sprint=&qf=%d", hidden), nil, 200))
	if strings.Contains(page, fmt.Sprintf(`data-qf-id="%d"`, hidden)) || strings.Contains(page, `name="qf"`) || strings.Contains(page, "zq") {
		t.Error("фильтр чужого проекта выдан или применён")
	}
	path := fmt.Sprintf("/api/v1/quick-filters/%d", hidden)
	w.member.want(t, "PATCH", path, map[string]any{"name": "x"}, 404)
	w.member.want(t, "DELETE", path, nil, 404)
	for _, p := range []string{"", "infra"} {
		w.member.want(t, "POST", "/api/v1/quick-filters", map[string]any{"project": p, "name": "x", "jql": "type = bug"}, 403)
	}
}

// администратор проекта с частичной видимостью не сохраняет то, чего сам потом не увидит
func TestQuickFilterHiddenFromAuthor(t *testing.T) {
	w := zqSeed(t, true)
	path := "/api/v1/quick-filters"
	mk := func(s *sess, jql string, code int) []byte {
		return s.want(t, "POST", path, map[string]any{"project": "infra", "name": "n-" + jql, "jql": jql}, code)
	}
	var old qfItem
	if err := json.Unmarshal(w.admin.want(t, "POST", path, map[string]any{"project": "infra", "name": "old", "jql": "fixVersion = zqver", "author": "seed"}, 201), &old); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	u, err := w.st.UserByName(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, w.admin, "infra", u.ID, "administrator")
	for _, jql := range []string{"fixVersion = zqver", "fixVersion = no-such"} {
		if b := mk(w.member, jql, 400); !strings.Contains(string(b), "err.quick.hidden") || strings.Contains(string(b), "zqhid") {
			t.Errorf("%s: %s", jql, b)
		}
	}
	var own qfItem
	_ = json.Unmarshal(mk(w.member, "type = bug", 201), &own)
	w.member.want(t, "PATCH", fmt.Sprintf("%s/%d", path, own.ID), map[string]any{"jql": "fixVersion = zqver"}, 400)
	// уже сохранённый остаётся видящим всё, для остальных его нет
	hidden := fmt.Sprintf("%s/%d", path, old.ID)
	w.member.want(t, "PATCH", hidden, map[string]any{"name": "x"}, 404)
	w.member.want(t, "DELETE", hidden, nil, 404)
	if got := qfNames(qfList(t, w.admin.want(t, "GET", path+"?project=infra", nil, 200))); !slices.Contains(got, "old") {
		t.Errorf("админу: %v", got)
	}
}
