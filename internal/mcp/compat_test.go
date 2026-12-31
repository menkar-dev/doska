package mcp

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolShape struct {
	Sets     []string             `json:"sets"`
	Required []string             `json:"required"`
	Params   map[string]paramSpec `json:"params"`
}

type paramSpec struct {
	Type any   `json:"type"`
	Enum []any `json:"enum,omitempty"`
}

func memClient(t *testing.T) (*mcp.ClientSession, *service.Service) {
	t.Helper()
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
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, svc
}

func listed(t *testing.T, cs *mcp.ClientSession) map[string]*jsonschema.Schema {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*jsonschema.Schema{}
	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		s := &jsonschema.Schema{}
		if err := json.Unmarshal(raw, s); err != nil {
			t.Fatal(err)
		}
		out[tool.Name] = s
	}
	return out
}

// testdata/tools_snapshot.json is what agents already send: a tool or a parameter may be added to it, never
// removed or retyped. Removing one needs a deprecation note in its description for a release first.
func TestToolsKeepTheSnapshot(t *testing.T) {
	raw, err := os.ReadFile("testdata/tools_snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]toolShape
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	cs, _ := memClient(t)
	now := listed(t, cs)
	for name, w := range want {
		s, ok := now[name]
		if !ok {
			t.Errorf("tool %s is gone", name)
			continue
		}
		for _, set := range w.Sets {
			if !inSet(set, name) {
				t.Errorf("%s left the set %s", name, set)
			}
		}
		for _, r := range s.Required {
			if !slices.Contains(w.Required, r) {
				t.Errorf("%s: %s became required", name, r)
			}
		}
		for param, p := range w.Params {
			got, ok := s.Properties[param]
			if !ok {
				t.Errorf("%s: parameter %s is gone", name, param)
				continue
			}
			var spec paramSpec
			b, _ := json.Marshal(got)
			if err := json.Unmarshal(b, &spec); err != nil {
				t.Fatal(err)
			}
			if a, b := jsonOf(p.Type), jsonOf(spec.Type); a != b && !(p.Type == "" && spec.Type == nil) {
				t.Errorf("%s: %s was %s, is %s", name, param, a, b)
			}
			for _, v := range p.Enum {
				if !slices.Contains(spec.Enum, v) {
					t.Errorf("%s: %s no longer takes %v", name, param, v)
				}
			}
		}
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: %v", tool, args, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatalf("%s %v: %s", tool, args, text)
	}
	return text
}

// testdata/agent_calls.json: calls in the shape agents make them, with invented content.
func TestRecordedAgentCalls(t *testing.T) {
	raw, err := os.ReadFile("testdata/agent_calls.json")
	if err != nil {
		t.Fatal(err)
	}
	var calls []struct {
		Tool string         `json:"tool"`
		Args map[string]any `json:"args"`
		Want string         `json:"want"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		t.Fatal(err)
	}
	cs, _ := memClient(t)
	for _, c := range calls {
		if got := call(t, cs, c.Tool, c.Args); !strings.Contains(got, c.Want) {
			t.Errorf("%s %v: no %q in %s", c.Tool, c.Args, c.Want, got)
		}
	}
}

func TestCustomFieldsInToolDescriptions(t *testing.T) {
	cs, svc := memClient(t)
	before := listed(t, cs)
	name := "Environment"
	if _, err := svc.Fields().Create(context.Background(), service.FieldInputDTO{Name: &name, Type: "select"}); err != nil {
		t.Fatal(err)
	}
	now := listed(t, cs)
	for tool := range customValueTools {
		was, is := before[tool].Properties["fields"].Description, now[tool].Properties["fields"].Description
		if strings.Contains(was, "cf_") || is != was+". Fields: cf_environment (Environment, select)" {
			t.Errorf("%s: %q -> %q", tool, was, is)
		}
	}
	if got := now["list_tasks"].Properties["fields"].Description; got != before["list_tasks"].Properties["fields"].Description {
		t.Errorf("list_tasks: its fields is a projection, got %q", got)
	}
}
