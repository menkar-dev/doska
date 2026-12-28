package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestReportsOverRESTMCPAndUI(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	sp := store.MkSprint(t, s, "infra", "<script>x</script>", 0)
	store.Must(t, store.ErrOnly(s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("<i>v</i>"), Author: "test"})))
	store.Mk(t, s, "a", func(n *store.NewTask) {
		n.Project = "infra"
		n.Points = store.PtrInt(2)
		n.Sprint = store.Itoa(sp.ID)
		n.FixVersion = "<i>v</i>"
	})
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})))
	h, err := newEnrollingHandler(s, nil, Config{noAuth: true, AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	var bd struct{ Burndown []store.BurnDay }
	json.Unmarshal(call(t, srv, "GET", "/api/reports/burndown?project=infra", nil, 200), &bd)
	if len(bd.Burndown) == 0 {
		t.Fatal("REST burndown пуст")
	}
	call(t, srv, "GET", "/api/reports/burndown?sprint="+store.Itoa(sp.ID), nil, 200)
	call(t, srv, "GET", "/api/reports/burndown?sprint=abc", nil, 404)
	call(t, srv, "GET", "/api/reports/velocity?project=infra&n=3", nil, 200)
	call(t, srv, "GET", "/api/reports/velocity?project=infra&n=-1", nil, 400)
	call(t, srv, "GET", "/api/reports/flow?project=infra&days=7&unit=points", nil, 200)
	call(t, srv, "GET", "/api/reports/flow?project=infra&days=7&unit=x", nil, 400)
	call(t, srv, "GET", "/api/reports/releases?project=infra", nil, 200)
	call(t, srv, "GET", "/api/reports/releases?project=nope", nil, 404)

	for kind, want := range map[string]string{"burndown": `"burndown"`, "velocity": `"average"`, "flow": `"days"`, "releases": `"by_category"`} {
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_report", "arguments": map[string]any{"kind": kind, "project": "infra"}}))
		if isErr || !strings.Contains(txt, want) {
			t.Fatalf("get_report %s: %s", kind, txt)
		}
	}
	if txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_report", "arguments": map[string]any{"kind": "pie"}})); !isErr {
		t.Fatalf("get_report pie: %s", txt)
	}

	page := string(call(t, srv, "GET", "/reports?project=infra", nil, 200))
	for _, want := range []string{`class="burndown"`, `class="chart cfd"`, "Velocity appears", "&lt;script&gt;x&lt;/script&gt;", "&lt;i&gt;v&lt;/i&gt;", `class="relbar"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("страница отчётов без %q", want)
		}
	}
	if strings.Contains(page, "<script>x") || strings.Contains(page, "<i>v</i>") {
		t.Fatal("страница отчётов не экранирует имена")
	}
	call(t, srv, "GET", "/reports?project=infra&days=abc", nil, 400)
	if p := string(call(t, srv, "GET", "/reports?project=nope", nil, 200)); !strings.Contains(p, `There is no project &#34;nope&#34;`) {
		t.Fatal("неизвестный проект")
	}
}
