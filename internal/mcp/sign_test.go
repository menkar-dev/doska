package mcp

import (
	"context"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Признак личного токена без имени подписи — отказ, а не неподписанный вызов.
func TestSignByTokenFailsClosed(t *testing.T) {
	reached := false
	next := func(context.Context, string, mcp.Request) (mcp.Result, error) { reached = true; return nil, nil }
	h := signByToken(next)
	for name, hdr := range map[string]http.Header{
		"без имени":  {PersonalHeader: {"1"}},
		"битое имя":  {PersonalHeader: {"1"}, SignedAsHeader: {"%zz"}},
		"пустое имя": {PersonalHeader: {"1"}, SignedAsHeader: {""}},
	} {
		reached = false
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "add_comment"}, Extra: &mcp.RequestExtra{Header: hdr}}
		if _, err := h(context.Background(), "tools/call", req); err == nil || reached {
			t.Errorf("%s: вызов прошёл (err %v)", name, err)
		}
	}
	reached = false
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "add_comment"}, Extra: &mcp.RequestExtra{Header: http.Header{}}}
	if _, err := h(context.Background(), "tools/call", req); err != nil || !reached {
		t.Errorf("общий токен: %v %v", err, reached)
	}
}
