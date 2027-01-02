package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// create_task without a project refuses with the service's text (err.project.unknown), not with the raw trigger.
func TestMCPCreateTaskRequiresProject(t *testing.T) {
	cs, _ := memClient(t)
	ctx := context.Background()
	// Without the project key the tool schema rejects the call (required).
	if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "create_task", Arguments: map[string]any{"title": "x", "author": "a"}}); err == nil && !res.IsError {
		t.Fatal("create_task без project принят")
	}
	// An empty project passes the schema and the service rejects it.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "create_task", Arguments: map[string]any{"title": "x", "author": "a", "project": ""}})
	if err != nil {
		t.Fatal(err)
	}
	var txt string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			txt += tc.Text
		}
	}
	if !res.IsError || !strings.Contains(txt, `project "" does not exist`) {
		t.Fatalf("ждали отказ про проект, получили isError=%v %q", res.IsError, txt)
	}
}
