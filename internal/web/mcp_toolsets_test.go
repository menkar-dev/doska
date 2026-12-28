package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A tool set is a filter for context: the admin set gives an ordinary agent nothing it does not have without it.
func TestMCPToolSetDoesNotWidenRights(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	token, _ := agentWithRole(t, srv, admin, "bot", "developer")
	create := func(query string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "create_project", "arguments": map[string]any{"key": "zzz", "name": "Z", "prefix": "ZZZ"}}})
		req, _ := http.NewRequest("POST", srv.URL+"/mcp"+query, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var out struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &out) != nil || !out.Result.IsError || len(out.Result.Content) == 0 {
			t.Fatalf("%q: the call was not refused: %d %s", query, res.StatusCode, raw)
		}
		return out.Result.Content[0].Text
	}
	if all, narrowed := create(""), create("?tools=admin"); all != narrowed {
		t.Errorf("refusals differ:\nall:   %s\nadmin: %s", all, narrowed)
	} else if !strings.Contains(all, "administrators only") {
		t.Errorf("not a refusal for lack of rights: %s", all)
	}
}
