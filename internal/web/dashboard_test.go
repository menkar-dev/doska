package web

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestDashboardOverRESTMCPAndUI(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	a := store.Mk(t, s, "<em>моя</em>", func(n *store.NewTask) { n.Project = "infra"; n.Assignee = store.Owner() })
	store.Mk(t, s, "чужая <b>ждёт</b>", func(n *store.NewTask) { n.Project = "infra"; n.Assignee = "claude-a"; n.BlockedBy = []int64{a} })
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("<i>r</i>"), Author: "test"})))
	h, err := newEnrollingHandler(s, nil, Config{noAuth: true, AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	if out := string(call(t, srv, "GET", "/api/dashboard", nil, 200)); !strings.Contains(out, `"mine_total": 1`) && !strings.Contains(out, `"mine_total":1`) {
		t.Fatalf("REST: %s", out)
	}
	call(t, srv, "GET", "/api/dashboard?assignee=agents", nil, 400)
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_dashboard", "arguments": map[string]any{"assignee": "claude-a"}}))
	if isErr || !strings.Contains(txt, `"who": "claude-a"`) || !strings.Contains(txt, `"mine_total": 1`) {
		t.Fatalf("get_dashboard: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_dashboard", "arguments": map[string]any{}}))
	if isErr || !strings.Contains(txt, `"reason": "waits for INF-1"`) || !strings.Contains(txt, `"blocks": [`) {
		t.Fatalf("get_dashboard владельца: %s", txt)
	}

	page := string(call(t, srv, "GET", "/dashboard", nil, 200))
	for _, want := range []string{"My issues", "&lt;em&gt;моя&lt;/em&gt;", "чужая &lt;b&gt;ждёт&lt;/b&gt;", "holds 1", "&lt;i&gt;r&lt;/i&gt;"} {
		if !strings.Contains(page, want) {
			t.Fatalf("дашборд без %q", want)
		}
	}
	if strings.Contains(page, "<em>моя") || strings.Contains(page, "<i>r</i>") {
		t.Fatal("дашборд не экранирует")
	}
	page = string(call(t, srv, "GET", "/dashboard?assignee="+url.QueryEscape(`"><script>`), nil, 200))
	if strings.Contains(page, `"><script>`) {
		t.Fatal("имя исполнителя не экранировано")
	}
	call(t, srv, "GET", "/dashboard?assignee=none", nil, 400)
}
