package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A panic in an MCP handler becomes an error.
func TestMCPRecoversPanics(t *testing.T) {
	h := recoverMCP(func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("бум") })
	res, err := h(context.Background(), "tools/call", nil)
	if res != nil || err == nil || !strings.Contains(err.Error(), "internal server error") {
		t.Fatalf("recover: %v %v", res, err)
	}
}
