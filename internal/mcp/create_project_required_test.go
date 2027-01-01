package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// create_task without a project refuses with the service's text (err.project.unknown), not with the raw trigger.
func TestMCPCreateTaskRequiresProject(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	ct, stt := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(st, service.New(st)).Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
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
