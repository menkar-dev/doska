package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

const draftID, draftGoal = "987654321", "zzdraftgoal"

// Every page, every GET of the API and every reading MCP tool, a route or a tool added later included: an empty draft
// changes nothing in any answer, and a draft with issues gives away neither its id nor anything else of its row.
func TestNothingShowsTheDraftSprint(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	ctx := context.Background()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"})))
	for range 5 {
		store.Mk(t, st, "x", func(n *store.NewTask) { n.Project = "infra"; n.Points = store.PtrInt(3) })
	}
	done := store.MkSprint(t, st, "infra", "Sprint 1", 20)
	store.Must(t, store.ErrOnly(st.Update(ctx, 1, store.Patch{Sprint: store.Ptr("Sprint 1"), Author: "test"})))
	store.Must(t, store.ErrOnly(st.StartSprint(ctx, done.ID, store.SprintInput{Author: "test"})))
	now = now.Add(24 * time.Hour)
	store.Must(t, store.ErrOnly(st.CompleteSprint(ctx, done.ID, store.CompleteInput{MoveTo: "backlog", Author: "test"})))

	h, err := newEnrollingHandler(st, Config{noAuth: true, AllowedHosts: []string{"*"}, HealthSecret: testHealthSecret})
	store.Must(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	urls := draftSweepURLs(t, h)
	tools := readingTools(t, srv)
	fetch := func() map[string]string {
		out := map[string]string{}
		for _, u := range urls {
			req, _ := http.NewRequest("GET", srv.URL+u, nil)
			c, cancel := context.WithTimeout(ctx, 2*time.Second)
			resp, err := http.DefaultClient.Do(req.WithContext(c))
			if err == nil {
				b := new(strings.Builder)
				// the event stream never ends: what came before the deadline is its answer
				_, _ = io.Copy(b, resp.Body)
				resp.Body.Close()
				out["GET "+u] = resp.Status + "\n" + b.String()
			}
			cancel()
		}
		for _, name := range tools {
			for _, args := range []map[string]any{{}, {"project": "infra"}, {"id": "1"}, {"kind": "velocity"}, {"kind": "burndown"},
				{"jql": "sprint is not empty"}, {"jql": "sprint = active"}, {"query": "sprint = "}} {
				ok, text := mcpTool(t, srv, "", name, args)
				if ok {
					b, _ := json.Marshal(args)
					out["MCP "+name+" "+string(b)] = text
				}
			}
		}
		return out
	}

	first, without := fetch(), fetch()
	if len(without) < 100 {
		t.Fatalf("only %d answers: the sweep is not complete", len(without))
	}
	store.MustExec(t, st.DB, `INSERT INTO sprint_rows(id, name, goal, state, created_at) VALUES (`+draftID+`, '', '`+draftGoal+`', 'draft', ?)`, st.Stamp())
	for k, v := range fetch() {
		// an answer that differs by itself says nothing
		if first[k] == without[k] && v != without[k] {
			t.Errorf("%s changes with an empty draft:\n%s", k, firstDifference(without[k], v))
		}
	}

	for _, id := range []int64{2, 3} {
		store.Must(t, store.ErrOnly(st.Update(ctx, id, store.Patch{Sprint: store.Ptr("next"), Author: "test"})))
	}
	held := fetch()
	for name, body := range map[string]map[string]any{"/api/v1/issues/2": {"title": "renamed"}, "/api/v1/issues/4": {"sprint": "next"}} {
		body["author"] = "test"
		code, out := withToken(t, srv, "", "PATCH", name+"?verbose=true", body)
		if code != http.StatusOK {
			t.Fatalf("PATCH %s: %d %s", name, code, out)
		}
		held["PATCH "+name] = string(out)
	}
	ok, out := mcpTool(t, srv, "", "update_task", map[string]any{"id": "5", "sprint": "next", "author": "test", "verbose": true})
	if !ok {
		t.Fatal(out)
	}
	held["MCP update_task"] = out
	given := regexp.MustCompile(draftID + "|" + draftGoal)
	for k, v := range held {
		if at := given.FindStringIndex(v); at != nil {
			t.Errorf("%s gives the draft away: …%s…", k, v[max(at[0]-150, 0):min(at[1]+100, len(v))])
		}
	}
	if !strings.Contains(held["GET /api/v1/issues/2"], `"next_sprint":true`) {
		t.Errorf("the issue does not wait for the next sprint: %s", held["GET /api/v1/issues/2"])
	}
	for _, u := range []string{"/sprints/" + draftID, "/api/v1/sprints/" + draftID} {
		req, _ := http.NewRequest("GET", srv.URL+u, nil)
		resp, err := http.DefaultClient.Do(req)
		store.Must(t, err)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %s", u, resp.Status)
		}
	}
}

func draftSweepURLs(t *testing.T, h http.Handler) []string {
	t.Helper()
	param := regexp.MustCompile(`\{[a-zA-Z]+\}`)
	var out []string
	for _, p := range h.(interface{ muxPatterns() []string }).muxPatterns() {
		path, ok := strings.CutPrefix(p, "GET ")
		if !ok || strings.Contains(path, "/static/") || strings.HasSuffix(path, "/events") && !strings.Contains(path, "{id}") {
			continue
		}
		path = strings.ReplaceAll(path, "{$}", "")
		if strings.Contains(path, "{key}") {
			path = strings.ReplaceAll(path, "{key}", "infra")
			if strings.Contains(p, "/browse/") || strings.Contains(p, "/t/") {
				path = strings.ReplaceAll(path, "infra", "INF-2")
			}
		}
		out = append(out, param.ReplaceAllString(path, "1"))
	}
	for _, base := range []string{"", "/api/v1"} {
		out = append(out, base+"/issues/2", base+"/sprints?closed=1", base+"/reports?project=infra", base+"/issues?sprint=next", base+"/issues?sprint=active",
			base+"/issues?jql=sprint+is+empty", base+"/issues?jql=sprint+is+not+empty", base+"/jql/suggest?jql=sprint+%3D+&cursor=9", base+"/search?q=x")
	}
	out = append(out, "/sprints/2", "/reports/velocity?project=infra", "/reports/burndown?sprint=1", "/backlog?project=infra", "/sprints/plan?project=infra",
		"/?project=infra")
	slices.Sort(out)
	return slices.Compact(out)
}

func readingTools(t *testing.T, srv *httptest.Server) (names []string) {
	t.Helper()
	code, out := withToken(t, srv, "", "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	var r struct {
		Result struct {
			Tools []struct {
				Name        string
				Annotations struct{ ReadOnlyHint bool }
			}
		}
	}
	if err := json.Unmarshal(out, &r); code != 200 || err != nil {
		t.Fatalf("tools/list: %d %v", code, err)
	}
	for _, x := range r.Result.Tools {
		reads := x.Annotations.ReadOnlyHint
		for _, p := range []string{"get_", "list_", "search", "jql_", "my_", "project_"} {
			reads = reads || strings.HasPrefix(x.Name, p)
		}
		if reads {
			names = append(names, x.Name)
		}
	}
	if len(names) < 20 {
		t.Fatalf("reading tools: %v", names)
	}
	return names
}

func firstDifference(a, b string) string {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	from := max(i-120, 0)
	return "- " + a[from:min(i+120, len(a))] + "\n+ " + b[from:min(i+120, len(b))]
}
