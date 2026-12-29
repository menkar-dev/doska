package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

func TestCreatorInSearch(t *testing.T) {
	srv, st := usersServer(t, "infra", "docs")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, miaSess := newUser(t, admin, "mia")
	leo, leoSess := newUser(t, admin, "leo")
	for _, u := range []int64{mia.ID, leo.ID} {
		setRole(t, admin, "infra", u, "developer")
	}
	bot, _ := agentWithRole(t, srv, admin, "bot-docs", "developer")
	for title, s := range map[string]*sess{"by-mia": miaSess, "by-leo": leoSess, "by-owner": admin} {
		s.want(t, "POST", "/api/v1/issues", map[string]any{"title": title, "project": "infra", "assignee": "mia"}, 201)
	}
	store.Mk(t, st, "orphan", func(n *store.NewTask) { n.Project = "infra"; n.Author = "ghost" })

	path := func(q string) string { return "/api/v1/search?jql=" + url.QueryEscape(q) }
	check := func(who string, got []string, want ...string) {
		t.Helper()
		if want == nil {
			want = []string{}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", who, got, want)
		}
	}
	for q, want := range map[string][]string{
		"creator = currentUser()":      {"by-mia"},
		"reporter = me":                {"by-mia"},
		"creator = leo":                {"by-leo"},
		"reporter IN (mia, leo)":       {"by-leo", "by-mia"},
		"creator NOT IN (mia, leo)":    {"by-owner", "orphan", "seed bot-docs"},
		"creator != currentUser()":     {"by-leo", "by-owner", "orphan", "seed bot-docs"},
		"creator IS EMPTY":             {"orphan"},
		"reporter IS NOT EMPTY":        {"by-leo", "by-mia", "by-owner", "seed bot-docs"},
		"creator = nobody":             nil,
		"creator IN agents()":          {"seed bot-docs"},
		"creator in agents":            {"seed bot-docs"},
		"creator = leo OR creator = x": {"by-leo"},
	} {
		check(q, titles(t, miaSess.want(t, "GET", path(q), nil, 200)), want...)
	}
	check("owner", titles(t, admin.want(t, "GET", path("creator = currentUser()"), nil, 200)), "by-owner")
	check("shared token", tokenTitles(t, srv, usersToken, path("creator = me")), "by-owner")
	check("agent", tokenTitles(t, srv, bot, path("reporter = currentUser()")), "seed bot-docs")
	if ok, out := mcpTool(t, srv, bot, "search_tasks", map[string]any{"jql": "creator = leo"}); !ok || !strings.Contains(out, "by-leo") || strings.Contains(out, "by-mia") {
		t.Errorf("MCP: %v %s", ok, out)
	}
	if out := string(miaSess.want(t, "GET", path("creator = nobody()"), nil, 400)); !strings.Contains(out, "creator has no function nobody()") {
		t.Errorf("error: %s", out)
	}
	var f struct{ ID int64 }
	json.Unmarshal(miaSess.want(t, "POST", "/api/v1/filters", map[string]any{"name": "mine", "jql": "reporter = currentUser()"}, 201), &f)
	var list struct{ Counts map[string]int }
	json.Unmarshal(miaSess.want(t, "GET", "/api/v1/filters?counts=true", nil, 200), &list)
	if list.Counts[fmt.Sprint(f.ID)] != 1 {
		t.Errorf("saved filter: %v", list.Counts)
	}
}

// Visibility of the names is covered by TestInvisible*.
func TestCreatorSuggestions(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	newUser(t, admin, "mia")
	suggest := func(q string) string {
		return string(admin.want(t, "GET", fmt.Sprintf("/api/v1/jql/suggest?q=%s&pos=%d", url.QueryEscape(q), len(q)), nil, 200))
	}
	if out := suggest("cre"); !strings.Contains(out, `"creator"`) {
		t.Errorf("field: %s", out)
	}
	for _, q := range []string{"creator = ", "reporter IN ("} {
		if out := suggest(q); !strings.Contains(out, "currentUser()") || !strings.Contains(out, `"mia"`) || strings.Contains(out, `"count"`) {
			t.Errorf("%q: %s", q, out)
		}
	}
}

func TestPGCreatorUsesIndex(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"})))
	_, err := s.CreateUser(ctx, store.UserInput{Username: "ada", Password: "pass-word-123"})
	store.Must(t, err)
	store.Mk(t, s, "one", func(n *store.NewTask) { n.Project = "infra"; n.Author = "ada" })
	store.MustExec(t, s.DB, `INSERT INTO tasks (title, status_id, project, rank, search, created_at, updated_at, type, seq)
		SELECT title || g, status_id, project, rank + g, search, created_at, updated_at, type, seq + g FROM tasks, generate_series(1, 10000) g`)
	store.MustExec(t, s.DB, `ANALYZE tasks`)
	q, err := jql.CompileJQL(ctx, s.DB, "creator = ada", time.Now())
	store.Must(t, err)
	rows, err := s.DB.QueryContext(ctx, `EXPLAIN SELECT t.id FROM tasks t WHERE `+q.Where, q.Args...)
	store.Must(t, err)
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var l string
		store.Must(t, rows.Scan(&l))
		plan.WriteString(l + "\n")
	}
	if !strings.Contains(plan.String(), "tasks_author_id") {
		t.Errorf("no index:\n%s", plan.String())
	}
}
