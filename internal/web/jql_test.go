package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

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

// ORDER BY project с направлением: выражение порядка содержит и запятую, и пробел (раньше
// ORDER BY project DESC рвалось по «, » и падало синтаксической ошибкой).
func TestJQLOrderByProject(t *testing.T) {
	s, id := jqlStore(t)
	for _, c := range []struct {
		jql  string
		want []string
	}{
		{"ORDER BY project", []string{"bug", "story", "done", "web"}},
		{"ORDER BY project DESC", []string{"web", "bug", "story", "done"}},
		{"ORDER BY project DESC, key DESC", []string{"web", "done", "story", "bug"}},
		{"ORDER BY title DESC", []string{"done", "bug", "web", "story"}},
		{"ORDER BY due DESC, key", []string{"bug", "story", "done", "web"}}, // пустые в конце при любом направлении
	} {
		got := searchIDs(t, s, c.jql)
		want := []int64{}
		for _, k := range c.want {
			want = append(want, id[k])
		}
		if len(got) != len(want) {
			t.Errorf("%s: %v, нужно %v", c.jql, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: %v, нужно %v", c.jql, got, want)
				break
			}
		}
	}
}

func TestJQLSemantics(t *testing.T) {
	s, id := jqlStore(t)
	cases := []struct {
		jql  string
		want []string
	}{
		{"project = infra", []string{"bug", "story", "done"}},
		{"project = WEB", []string{"web"}}, // префикс
		{`project = "Веб-сайт"`, []string{"web"}},
		{"type = bug", []string{"bug"}},
		{"type IN (bug, story)", []string{"bug", "story"}},
		{"type NOT IN (bug, story)", []string{"done", "web"}},
		{"status = done", []string{"done"}},
		{`status = "Done"`, []string{"done"}},
		{"category NOT IN (done, cancelled)", []string{"bug", "story", "web"}},
		{"label = ui", []string{"bug", "story"}},
		{"label = api AND label = ui", []string{"story"}},
		{"label IS EMPTY", []string{"done", "web"}},
		{"label != api", []string{"bug", "done", "web"}},
		{"assignee = currentUser()", []string{"bug"}},
		{"assignee = claude-a OR assignee = owner", []string{"bug", "story"}},
		{"assignee IS EMPTY", []string{"done", "web"}},
		{"priority = P0", []string{"bug"}},
		{"priority > P2", []string{"bug", "web"}},
		{"priority <= P2", []string{"story", "done"}},
		{"sprint IN openSprints()", []string{"bug"}},
		{`sprint = "Спринт 1"`, []string{"bug"}},
		{"sprint IS EMPTY AND project = infra", []string{"story", "done"}},
		{"fixVersion = 1.0", []string{"story"}},
		{"fixVersion IN unreleasedVersions()", []string{"story"}},
		{"fixVersion IS EMPTY", []string{"bug", "done", "web"}},
		{`text ~ "вход"`, []string{"bug"}},
		{`text ~ "ПРЕВЬЮ"`, []string{"story"}},
		{`title ~ "вложения"`, []string{"story"}},
		{`description !~ "превью"`, []string{"bug", "done", "web"}},
		{"created >= 2026-12-03", []string{"story", "done", "web"}},
		{"created < 2026-12-03", []string{"bug"}},
		{"created = 2026-12-03", []string{"story"}},
		{"created > 2026-12-03", []string{"done", "web"}},
		{"created >= -1d", []string{"done", "web"}}, // «сейчас» — 2026-12-06 12:00
		{"created >= startOfWeek()", []string{"bug", "story", "done", "web"}},
		{"resolved IS NOT EMPTY", []string{"done"}},
		{"estimate >= 5", []string{"story"}},
		{"estimate IS EMPTY", []string{"done", "web"}},
		{"key = INF-1", []string{"bug"}},
		{"key IN (inf-002, 4)", []string{"story", "web"}},
		{"key = NOPE-9", []string{}},
		{"NOT (type = bug OR project = web)", []string{"story", "done"}},
		{"type = story OR type = bug AND priority = P0", []string{"story", "bug"}}, // AND сильнее OR
		{"(type = story OR type = bug) AND priority = P0", []string{"bug"}},
		{"blocked = false AND project = web", []string{"web"}},
		{`title ~ "x' OR 1=1 --"`, []string{}}, // значение — параметр, не SQL
		{"ORDER BY key", []string{"bug", "story", "done", "web"}},
	}
	for _, c := range cases {
		want := []int64{}
		for _, k := range c.want {
			want = append(want, id[k])
		}
		if got := searchIDs(t, s, c.jql); !sameSet(got, want) {
			t.Errorf("%s: %v, ждали %v", c.jql, got, want)
		}
	}
	// Порядок.
	if got := searchIDs(t, s, "project = infra ORDER BY priority DESC"); len(got) != 3 || got[0] != id["done"] || got[2] != id["bug"] {
		t.Errorf("ORDER BY priority DESC: %v", got)
	}
	if got := searchIDs(t, s, "ORDER BY estimate DESC, key"); got[0] != id["story"] || got[1] != id["bug"] {
		t.Errorf("ORDER BY estimate DESC: %v", got)
	}
	// Архивный проект: прячется, пока его не назвали.
	store.Must(t, store.ErrOnly(s.ArchiveProject(context.Background(), "web", true, "test")))
	if got := searchIDs(t, s, "priority = P1"); len(got) != 0 {
		t.Errorf("архивный без project: %v", got)
	}
	if got := searchIDs(t, s, "project = web"); len(got) != 1 {
		t.Errorf("архивный с project: %v", got)
	}
}

func TestJQLErrors(t *testing.T) {
	s, _ := jqlStore(t)
	for jql, want := range map[string]string{
		"colour = red":               "position 1: no field \"colour\"",
		"type = bug AND":             "position 15: expected a field",
		"(type = bug":                "position 12: parenthesis opened at position 1 is not closed",
		"type == bug":                "operator \"==\"",
		"type bug":                   "expected an operator after field type",
		"project = nope":             "project \"nope\" does not exist; existing: infra, web",
		"status = nope":              "status \"nope\" is not in any workflow",
		"type = feature":             "type \"feature\"",
		"created > yesterday":        "date \"yesterday\"",
		"type IN bug":                "expected a parenthesized list after IN",
		`text = "x"`:                 "is searched with ~",
		"title ~ \"x":                "string is not closed",
		"type = bug ORDER BY colour": "no sorting by \"colour\"",
		"type = bug ORDER priority":  "expected BY after ORDER",
		"type = bug project = infra": "unexpected «project»",
		"assignee = nobody()":        "assignee has no function nobody()",
		"status IS EMPTY":            "EMPTY is impossible",
		"estimate > lots":            "estimate \"lots\"",
		"":                           "empty query",
		strings.Repeat("a", 2001):    "longer than 2000",
		"type IN (" + strings.Repeat("bug,", 101) + "bug)": "more than 100",
	} {
		_, err := s.Search(context.Background(), store.SearchInput{JQL: jql})
		if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, ждали %q", jql[:min(40, len(jql))], err, want)
		}
	}
}

func TestSavedFilters(t *testing.T) {
	s, id := jqlStore(t)
	ctx := context.Background()
	f, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("Мои баги"), JQL: store.Ptr("type = bug ORDER BY priority"), Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("мои БАГИ"), JQL: store.Ptr("type = bug"), Author: "claude-a"}); !errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("дубль имени без учёта регистра: %v", err)
	}
	if _, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("плохой"), JQL: store.Ptr("colour = red"), Author: "claude-a"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("плохой запрос сохранён: %v", err)
	}
	res, err := s.Search(ctx, store.SearchInput{Filter: "мои баги"})
	if err != nil || res.Count != 1 || res.Tasks[0].ID != id["bug"] || res.Filter.ID != f.ID {
		t.Fatalf("поиск по фильтру: %v %+v", err, res)
	}
	// Правка: по токену только свой; владельца — никогда; владелец — любой.
	if _, err := s.UpdateFilter(ctx, f.ID, store.FilterInput{JQL: store.Ptr("type = story"), Author: "claude-b"}, false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("чужой фильтр по токену: %v", err)
	}
	if _, err := s.UpdateFilter(ctx, f.ID, store.FilterInput{JQL: store.Ptr("type = story"), Author: "claude-a"}, false); err != nil {
		t.Fatal(err)
	}
	own, _ := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("Владельца"), JQL: store.Ptr("project = infra"), Author: "владелец"})
	if err := s.DeleteFilter(ctx, own.ID, "владелец", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("фильтр владельца по токену: %v", err)
	}
	store.Must(t, s.DeleteFilter(ctx, f.ID, "владелец", true))
	if fs, _ := s.Filters(ctx); len(fs) != 1 {
		t.Fatalf("фильтры: %+v", fs)
	}
}

func TestSearchOverRESTMCPAndUI(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "баг <b>жирный</b>", "project": "infra", "type": "bug", "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "история", "project": "infra", "type": "story", "author": "владелец"}, 201)
	var res store.SearchResult
	json.Unmarshal(call(t, srv, "GET", "/api/search?jql="+url.QueryEscape("type = bug"), nil, 200), &res)
	if res.Count != 1 || res.Tasks[0].Key != "INF-1" {
		t.Fatalf("REST search: %+v", res)
	}
	body := call(t, srv, "GET", "/api/search?jql="+url.QueryEscape("type = feature"), nil, 400)
	if !strings.Contains(string(body), "type") {
		t.Fatalf("REST ошибка запроса: %s", body)
	}
	var f store.SavedFilter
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

func TestMigration12SavedFiltersWithSnapshot(t *testing.T) {
	store.SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v11.db")
	db := store.MigrateTo(t, path, 11)
	db.Close()
	s, err := store.OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v11 → v12: %v", err)
	}
	defer s.Close()
	snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v11-*.db"))
	if len(snaps) != 1 {
		t.Fatalf("снимок перед миграцией: %v", snaps)
	}
	if _, err := s.CreateFilter(context.Background(), store.FilterInput{Name: store.Ptr("Всё"), JQL: store.Ptr("ORDER BY key"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
}
