package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Budgets per set: listed tools, and tokens (characters/4) of the listed tools plus instructions.
var setBudgets = map[string]struct{ tools, tokens int }{
	"dev": {12, 5000}, "review": {12, 5000}, "designer": {12, 5000},
	"qa": {13, 6000}, "analyst": {20, 7700}, "lead": {48, 13500}, "admin": {36, 8100},
}

type setHeader string

func (h setHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	if h != "" {
		r.Header.Set(toolsHeader, string(h))
	}
	return http.DefaultTransport.RoundTrip(r)
}

func setTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(McpHandler(st, service.New(st)))
	t.Cleanup(srv.Close)
	return srv
}

func connectSet(t *testing.T, url, header string) (*mcp.ClientSession, error) {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: setHeader(header)}, DisableStandaloneSSE: true}, nil)
	if err == nil {
		t.Cleanup(func() { cs.Close() })
	}
	return cs, err
}

func listNames(t *testing.T, cs *mcp.ClientSession) (names []string, raw string) {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil || res.NextCursor != "" {
		t.Fatalf("tools/list: %v", err)
	}
	for _, x := range res.Tools {
		names = append(names, x.Name)
	}
	b, _ := json.Marshal(res.Tools)
	return names, string(b)
}

func TestToolSetTable(t *testing.T) {
	cs, err := connectSet(t, setTestServer(t).URL, "")
	if err != nil {
		t.Fatal(err)
	}
	registered, _ := listNames(t, cs)
	for _, name := range registered {
		if len(strings.Fields(toolSets[name])) == 0 {
			t.Errorf("tool %s is in no set: add it to toolSets", name)
		}
	}
	for name, sets := range toolSets {
		if !slices.Contains(registered, name) {
			t.Errorf("toolSets names an unknown tool %s", name)
		}
		for _, s := range strings.Fields(sets) {
			if !slices.Contains(roleSets, s) {
				t.Errorf("%s: unknown set %s", name, s)
			}
		}
	}
}

func TestToolSetBudgets(t *testing.T) {
	url := setTestServer(t).URL
	for _, set := range append(slices.Clone(roleSets), setAll) {
		cs, err := connectSet(t, url+"?tools="+set, "")
		if err != nil {
			t.Fatal(err)
		}
		names, raw := listNames(t, cs)
		instr := cs.InitializeResult().Instructions
		tokens := (utf8.RuneCountInString(raw) + utf8.RuneCountInString(instr)) / 4
		t.Logf("%-8s tools %2d tokens %5d (instructions %d chars)", set, len(names), tokens, utf8.RuneCountInString(instr))
		if set == setAll {
			continue
		}
		b := setBudgets[set]
		if len(names) > b.tools || tokens > b.tokens {
			t.Errorf("%s: %d tools, %d tokens over the budget %d/%d", set, len(names), tokens, b.tools, b.tokens)
		}
		for name := range toolSets {
			if !inSet(set, name) && regexp.MustCompile(`\b`+name+`\b`).MatchString(instr) {
				t.Errorf("%s: instructions mention %s, which is not in the set", set, name)
			}
		}
		if !inSet(set, "list_tasks") && strings.Contains(raw, "First check list_tasks") {
			t.Errorf("%s: create_task sends the agent to list_tasks, which is not in the set", set)
		}
	}
}

func TestToolSetAllUnchanged(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(st)
	ct, stt := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := NewMCPServer(st, svc).Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	full, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { full.Close() })
	_, want := listNames(t, full)
	srv := httptest.NewServer(McpHandler(st, svc))
	t.Cleanup(srv.Close)
	for _, url := range []string{srv.URL, srv.URL + "?tools=all"} {
		cs, err := connectSet(t, url, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, got := listNames(t, cs); got != want {
			t.Errorf("%s: the tool list differs from the full one", url)
		}
		if cs.InitializeResult().Instructions != McpInstructions(DefaultRoles(svc)) {
			t.Errorf("%s: instructions differ", url)
		}
	}
}

func TestToolSetSelection(t *testing.T) {
	url := setTestServer(t).URL
	dev, err := connectSet(t, url+"?tools=dev", "")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := connectSet(t, url, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connectSet(t, url+"?tools=dev", "dev"); err != nil {
		t.Errorf("the same set twice: %v", err)
	}
	// Interleaved sessions on one server keep their own sets.
	for range 2 {
		d, _ := listNames(t, dev)
		a, _ := listNames(t, admin)
		if len(d) != 12 || slices.Contains(d, "create_project") || !slices.Contains(a, "create_project") || slices.Contains(a, "add_comment") {
			t.Fatalf("dev %v\nadmin %v", d, a)
		}
	}
	for name, c := range map[string]struct{ url, header, want string }{
		"unknown":  {url + "?tools=boss", "", `unknown tool set "boss"; sets: dev, review, qa, analyst, designer, lead, admin, all`},
		"header":   {url, "Dev", `unknown tool set "Dev"`},
		"empty":    {url + "?tools=", "", `unknown tool set ""`},
		"conflict": {url + "?tools=dev", "qa", "conflicting tool sets requested (dev, qa)"},
		"repeated": {url + "?tools=dev&tools=qa", "", "conflicting tool sets"},
	} {
		if _, err := connectSet(t, c.url, c.header); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestToolOutsideSet(t *testing.T) {
	url := setTestServer(t).URL
	ctx := context.Background()
	dev, err := connectSet(t, url+"?tools=dev", "")
	if err != nil {
		t.Fatal(err)
	}
	full, err := connectSet(t, url, "")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"title": "x", "project": "TSK", "author": "a"}
	res, err := dev.CallTool(ctx, &mcp.CallToolParams{Name: "create_task", Arguments: args})
	if err != nil || !res.IsError {
		t.Fatalf("%v %v", res, err)
	}
	want := `tool "create_task" is not in the "dev" tool set of this connection; it is in: qa, analyst, lead, all.`
	if got := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(got, want) {
		t.Errorf("refusal: %s", got)
	}
	found, err := full.CallTool(ctx, &mcp.CallToolParams{Name: "search_tasks", Arguments: map[string]any{"jql": `text ~ "x"`}})
	if err != nil || found.IsError || strings.Contains(found.Content[0].(*mcp.TextContent).Text, `"title":"x"`) {
		t.Errorf("the refused call did some work: %v %v", found, err)
	}
	if _, err := dev.CallTool(ctx, &mcp.CallToolParams{Name: "no_such_tool"}); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("unknown tool: %v", err)
	}
}
