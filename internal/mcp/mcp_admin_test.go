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

type adminMCP struct {
	t    *testing.T
	st   *store.Store
	tool func(name string, args map[string]any) (string, bool)
}

func (m *adminMCP) ok(name string, args map[string]any) string {
	m.t.Helper()
	txt, bad := m.tool(name, args)
	if bad {
		m.t.Fatalf("%s %v: %s", name, args, txt)
	}
	return txt
}

func (m *adminMCP) refused(name string, args map[string]any, want string) string {
	m.t.Helper()
	txt, bad := m.tool(name, args)
	if !bad || !strings.Contains(txt, want) {
		m.t.Fatalf("%s %v: ждали отказ с %q, получили bad=%v %s", name, args, want, bad, txt)
	}
	return txt
}

func copyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Не-администратор: все настройки закрыты так же, как в REST.
func TestMCPAdminToolsRequireAdmin(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateVersion(context.Background(), "infra", store.VersionInput{Name: store.Ptr("1.0"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	s := NewMCPServer(st, service.New(st))
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			return next(context.WithValue(ctx, store.PrincipalKey{}, &store.Principal{UserID: 7, Name: "ed", Roles: map[string]string{"infra": store.RoleEditor}}), method, req)
		}
	})
	ct, stt := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := s.Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	calls := map[string]map[string]any{
		"create_project":         {"key": "zzz"},
		"update_project":         {"key": "infra", "name": "x"},
		"archive_project":        {"key": "infra", "confirm": true},
		"unarchive_project":      {"key": "infra"},
		"set_project_checklists": {"project": "infra", "cf_dod": map[string]any{"enabled": true, "mode": "warn"}},
		"set_board_settings":     {"project": "infra", "show_backlog": false},
		"create_label":           {"key": "zzz"},
		"update_label":           {"key": "zzz", "name": "x"},
		"create_workflow":        {"name": "x"},
		"save_workflow":          {"id": 1, "name": "x", "statuses": []map[string]any{{"key": "a", "label": "A", "category": "backlog"}}},
		"set_project_workflow":   {"project": "infra", "workflow_id": 1},
		"update_version":         {"version": "1.0", "project": "infra", "name": "x"},
		"unrelease_version":      {"version": "1.0", "project": "infra"},
	}
	calls["get_audit"] = map[string]any{}
	for name, args := range calls {
		if name != "get_audit" {
			args["author"] = "claude-a"
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		txt := res.Content[0].(*mcp.TextContent).Text
		if low := strings.ToLower(txt); !res.IsError || !strings.Contains(low, "administrator") && !strings.Contains(low, `"administer"`) {
			t.Errorf("%s не-администратору: isError=%v %s", name, res.IsError, txt)
		}
	}
}
