package web

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestSearchOverRESTMCPAndUI(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "баг <b>жирный</b>", "project": "infra", "type": "bug", "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "история", "project": "infra", "type": "story", "author": "владелец"}, 201)
	var res searchPage
	json.Unmarshal(call(t, srv, "GET", "/api/search?jql="+url.QueryEscape("type = bug"), nil, 200), &res)
	if res.Count != 1 || res.Tasks[0].Key != "INF-1" {
		t.Fatalf("REST search: %+v", res)
	}
	body := call(t, srv, "GET", "/api/search?jql="+url.QueryEscape("type = feature"), nil, 400)
	if !strings.Contains(string(body), "type") {
		t.Fatalf("REST ошибка запроса: %s", body)
	}
	var f service.FilterDTO
	json.Unmarshal(call(t, srv, "POST", "/api/filters", map[string]any{"name": "истории", "jql": "type = story", "author": "владелец"}, 201), &f)
	call(t, srv, "GET", "/api/search?filter="+url.QueryEscape("Истории"), nil, 200)
	call(t, srv, "PATCH", "/api/filters/"+store.Itoa(f.ID), map[string]any{"jql": "type = bug", "author": "владелец"}, 200)

	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "search_tasks", "arguments": map[string]any{"jql": "project = infra ORDER BY key DESC"}}))
	if isErr || !strings.Contains(txt, `"count": 2`) || strings.Index(txt, "INF-2") > strings.Index(txt, "INF-1") {
		t.Fatalf("search_tasks: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "save_filter", "arguments": map[string]any{
		"name": "мой", "jql": "type = bug", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"author": "claude-test"`) {
		t.Fatalf("save_filter: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "save_filter", "arguments": map[string]any{
		"name": "истории", "jql": "type = epic", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "owner") {
		t.Fatalf("save_filter поверх фильтра владельца: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_filters", "arguments": map[string]any{}}))
	if isErr || !strings.Contains(txt, `"name": "мой"`) {
		t.Fatalf("list_filters: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "search_tasks", "arguments": map[string]any{"filter": "мой"}}))
	if isErr || !strings.Contains(txt, `"count": 1`) {
		t.Fatalf("search_tasks по фильтру: %s", txt)
	}

	// Страница: результаты, экранирование, ошибка с позицией.
	page := string(call(t, srv, "GET", "/search?jql="+url.QueryEscape("type = bug"), nil, 200))
	if !strings.Contains(page, "1 issues") || !strings.Contains(page, "баг &lt;b&gt;жирный&lt;/b&gt;") || strings.Contains(page, "<b>жирный") {
		t.Fatal("страница поиска: результат или экранирование")
	}
	page = string(call(t, srv, "GET", "/search?jql="+url.QueryEscape(`title ~ "<script>alert(1)</script>" AND colour = x`), nil, 200))
	if !strings.Contains(page, "no field &#34;colour&#34;") || strings.Contains(page, "<script>alert") {
		t.Fatal("страница поиска: ошибка или экранирование запроса")
	}
	page = string(call(t, srv, "GET", "/search?filter="+store.Itoa(f.ID), nil, 200))
	if !strings.Contains(page, "Filter «истории»") {
		t.Fatal("страница фильтра")
	}
}

// jqlStore — два проекта и набор задач с разными полями.
func jqlStore(t *testing.T) (*store.Store, map[string]int64) {
	t.Helper()
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "web", Name: store.Ptr("Веб-сайт"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("1.0"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateLabel(ctx, store.LabelInput{Key: "ui", Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateLabel(ctx, store.LabelInput{Key: "api", Author: "test"})))
	sp := store.MkSprint(t, s, "infra", "Спринт 1", 0)
	ids := map[string]int64{}
	ids["bug"] = store.Mk(t, s, "Падает вход", func(n *store.NewTask) {
		n.Project = "infra"
		n.Type = "bug"
		n.Priority = "P0"
		n.Tags = []string{"ui"}
		n.Assignee = "владелец"
		n.Points = store.PtrInt(3)
		n.Sprint = "Спринт 1"
	})
	day = day.AddDate(0, 0, 2)
	ids["story"] = store.Mk(t, s, "Вложения в задачах", func(n *store.NewTask) {
		n.Project = "infra"
		n.Type = "story"
		n.Priority = "P2"
		n.Tags = []string{"api", "ui"}
		n.Assignee = "claude-a"
		n.FixVersion = "1.0"
		n.Points = store.PtrInt(8)
		n.Description = "превью картинок"
	})
	day = day.AddDate(0, 0, 3)
	ids["done"] = store.Mk(t, s, "Старая готовая", func(n *store.NewTask) { n.Project = "infra"; n.Priority = "P3" }, store.WithStatus("done"))
	ids["web"] = store.Mk(t, s, "Лендинг", func(n *store.NewTask) { n.Project = "web"; n.Priority = "P1" })
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})))
	return s, ids
}

func searchIDs(t *testing.T, s *store.Store, jql string) []int64 {
	t.Helper()
	res, err := s.Search(context.Background(), store.SearchInput{JQL: jql})
	if err != nil {
		t.Fatalf("%s: %v", jql, err)
	}
	out := []int64{}
	for _, x := range res.Tasks {
		out = append(out, x.ID)
	}
	return out
}

func sameSet(a, b []int64) bool {
	x := append([]int64{}, a...)
	y := append([]int64{}, b...)
	sort.Slice(x, func(i, j int) bool { return x[i] < x[j] })
	sort.Slice(y, func(i, j int) bool { return y[i] < y[j] })
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
