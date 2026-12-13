package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// refusal — отказ в том виде, как его видит клиент канала: код (у REST и у отказа транспорта MCP)
// и текст.
type refusal struct {
	code, text string
}

func restRefusal(t *testing.T, srv *httptest.Server, method, path string, body any) refusal {
	t.Helper()
	st, out := asAgent(t, srv, method, path, body)
	if st < 400 {
		return refusal{code: "ok"}
	}
	var m struct{ Code, Error string }
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("%s %s: %d %s", method, path, st, out)
	}
	return refusal{m.Code, m.Error}
}

func mcpRefusal(t *testing.T, srv *httptest.Server, tool string, args map[string]any) refusal {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}})
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	req.Header.Set("Authorization", "Bearer "+usersToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		var m struct{ Code, Error string }
		if json.Unmarshal(raw, &m) != nil {
			t.Fatalf("%s: %d %s", tool, resp.StatusCode, raw)
		}
		return refusal{m.Code, m.Error}
	}
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v: %s", tool, err, raw)
	}
	if !out.Result.IsError {
		return refusal{code: "ok"}
	}
	return refusal{text: out.Result.Content[0].Text}
}

// TestRefusalsSameOnRESTAndMCP — один отказ, один текст: REST и MCP отдают одно и то же.
// Код у MCP виден только у отказа транспорта; у отказа инструмента совпадает текст, собранный по тому же ключу.
func TestRefusalsSameOnRESTAndMCP(t *testing.T) {
	srv, st := usersServer(t, "infra", "old")
	ctx := context.Background()
	if _, err := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"}); err != nil {
		t.Fatal(err)
	}
	mk := func(p string) *store.Task {
		x, err := st.Create(ctx, store.NewTask{Title: "fixture", Project: p, Author: "claude-a"})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	live, old := mk("infra"), mk("old")
	byAgent, err := st.Comment(ctx, live.ID, "claude-a", "by agent")
	if err != nil {
		t.Fatal(err)
	}
	byOwner, err := st.Comment(ctx, live.ID, "owner", "by owner")
	if err != nil {
		t.Fatal(err)
	}
	wAgent, err := st.LogWork(ctx, live.ID, store.LogWorkInput{Time: "1h", Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	wOwner, err := st.LogWork(ctx, live.ID, store.LogWorkInput{Time: "1h", Author: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}
	q := func(a string) string { return "?author=" + url.QueryEscape(a) }
	id := func(n int64) string { return fmt.Sprint(n) }

	type c struct {
		name      string
		rest, mcp func() refusal
	}
	var cases []c
	for _, a := range []string{"", "owner", "Владелец", "alice"} {
		a := a
		cases = append(cases, c{
			"comment/" + a,
			func() refusal {
				return restRefusal(t, srv, "POST", "/api/tasks/"+id(live.ID)+"/comments"+q(a), map[string]any{"text": "x"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "add_comment", map[string]any{"author": a, "id": live.ID, "text": "x"})
			},
		}, c{
			"create/" + a,
			func() refusal {
				return restRefusal(t, srv, "POST", "/api/tasks"+q(a), map[string]any{"title": "x", "project": "infra"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "create_task", map[string]any{"author": a, "title": "x", "project": "infra"})
			},
		})
	}
	cases = append(cases,
		c{"edit чужого",
			func() refusal {
				return restRefusal(t, srv, "PATCH", "/api/comments/"+id(byAgent.ID)+q("claude-b"), map[string]any{"text": "x"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "edit_comment", map[string]any{"author": "claude-b", "id": byAgent.ID, "text": "x"})
			}},
		c{"edit владельца",
			func() refusal {
				return restRefusal(t, srv, "PATCH", "/api/comments/"+id(byOwner.ID)+q("claude-a"), map[string]any{"text": "x"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "edit_comment", map[string]any{"author": "claude-a", "id": byOwner.ID, "text": "x"})
			}},
		c{"delete чужого",
			func() refusal {
				return restRefusal(t, srv, "DELETE", "/api/comments/"+id(byAgent.ID)+q("claude-b"), nil)
			},
			func() refusal {
				return mcpRefusal(t, srv, "delete_comment", map[string]any{"author": "claude-b", "id": byAgent.ID})
			}},
		c{"delete владельца",
			func() refusal {
				return restRefusal(t, srv, "DELETE", "/api/comments/"+id(byOwner.ID)+q("claude-a"), nil)
			},
			func() refusal {
				return mcpRefusal(t, srv, "delete_comment", map[string]any{"author": "claude-a", "id": byOwner.ID})
			}},
		c{"worklog чужого",
			func() refusal {
				return restRefusal(t, srv, "DELETE", "/api/worklog/"+id(wAgent.ID)+q("claude-b"), nil)
			},
			func() refusal {
				return mcpRefusal(t, srv, "delete_worklog", map[string]any{"author": "claude-b", "id": wAgent.ID})
			}},
		c{"worklog владельца",
			func() refusal {
				return restRefusal(t, srv, "DELETE", "/api/worklog/"+id(wOwner.ID)+q("claude-a"), nil)
			},
			func() refusal {
				return mcpRefusal(t, srv, "delete_worklog", map[string]any{"author": "claude-a", "id": wOwner.ID})
			}},
		c{"архив: update",
			func() refusal {
				return restRefusal(t, srv, "PATCH", "/api/tasks/"+id(old.ID)+q("claude-a"), map[string]any{"title": "x"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "update_task", map[string]any{"author": "claude-a", "id": old.ID, "title": "x"})
			}},
		c{"архив: worklog",
			func() refusal {
				return restRefusal(t, srv, "POST", "/api/tasks/"+id(old.ID)+"/worklog"+q("claude-a"), map[string]any{"time": "1h"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "log_work", map[string]any{"author": "claude-a", "id": old.ID, "time": "1h"})
			}},
		c{"архив: create",
			func() refusal {
				return restRefusal(t, srv, "POST", "/api/tasks"+q("claude-a"), map[string]any{"title": "x", "project": "old"})
			},
			func() refusal {
				return mcpRefusal(t, srv, "create_task", map[string]any{"author": "claude-a", "title": "x", "project": "old"})
			}},
	)
	for _, tc := range cases {
		r, m := tc.rest(), tc.mcp()
		if r.code == "ok" || m.code == "ok" {
			t.Errorf("%s: ждали отказ, rest=%q mcp=%q", tc.name, r.code, m.code)
			continue
		}
		t.Logf("%s\n  REST %s | %s\n  MCP  %s | %s", tc.name, r.code, r.text, m.code, m.text)
		if strings.TrimSpace(r.text) != strings.TrimSpace(m.text) {
			t.Errorf("%s: тексты разные\n  REST: %s\n  MCP:  %s", tc.name, r.text, m.text)
		}
		if m.code != "" && m.code != r.code {
			t.Errorf("%s: коды разные: REST %q, MCP %q", tc.name, r.code, m.code)
		}
	}
}

// Права ролей решаются только в интерфейсе (cookie): у токена роли нет, у MCP они недостижимы.
// Тест держит ключи отказов viewer / не участник / не админ, общие с REST.
func TestRoleRefusalKeys(t *testing.T) {
	srv, st := usersServer(t, "infra", "closed")
	ctx := context.Background()
	u, err := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMember(ctx, "infra", u.ID, store.RoleViewer); err != nil {
		t.Fatal(err)
	}
	task, err := st.Create(ctx, store.NewTask{Title: "fixture", Project: "infra", Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	for _, c := range []struct {
		name, method, path, code string
		body                     any
	}{
		{"viewer", "POST", fmt.Sprintf("/api/tasks/%d/comments", task.ID), "err.forbidden.read_only", map[string]any{"text": "x"}},
		{"не участник", "POST", "/api/tasks", "err.nf.project", map[string]any{"title": "x", "project": "closed"}},
		{"не админ", "POST", "/api/projects", "err.forbidden.admins_only", map[string]any{"key": "zzz"}},
	} {
		_, out := alice.do(t, c.method, c.path, c.body)
		var m struct{ Code string }
		if json.Unmarshal(out, &m) != nil || m.Code != c.code {
			t.Errorf("%s: код %q, ждали %q: %s", c.name, m.Code, c.code, out)
		}
	}
}
