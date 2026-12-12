package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Паника в обработчике MCP превращается в ошибку, процесс не падает.
func TestMCPRecoversPanics(t *testing.T) {
	h := recoverMCP(func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("бум") })
	res, err := h(context.Background(), "tools/call", nil)
	if res != nil || err == nil || !strings.Contains(err.Error(), "internal server error") {
		t.Fatalf("recover: %v %v", res, err)
	}
}
