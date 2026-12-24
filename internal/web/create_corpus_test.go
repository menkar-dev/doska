package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Создание задачи по REST и MCP: каждый отказ корпуса и несколько удач; тексты и дамп таблиц — байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run TestCreateCorpus (на SQLite и с -tags pg).
func TestCreateCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return day }
	ctx := context.Background()
	for _, k := range []string{"infra", "old", "dor"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	var out strings.Builder
	rest := func(path string, body map[string]any, _ int) []byte {
		t.Helper()
		body["author"] = "claude-dev"
		b, _ := json.Marshal(body)
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(&out, "-- POST %s %d\n%s\n", path, resp.StatusCode, raw)
		return raw
	}
	mcp := func(args map[string]any) {
		t.Helper()
		args["author"] = "claude-dev"
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": args}))
		fmt.Fprintf(&out, "-- mcp create_task err=%v\n%s\n", isErr, txt)
	}

	var closed, open struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Closed", "start_date": "2026-12-01", "end_date": "2026-12-02", "author": "claude-dev"}, 201), &closed)
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Open", "start_date": "2026-12-03", "end_date": "2026-12-09", "author": "claude-dev"}, 201), &open)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", closed.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", closed.ID), map[string]any{"move_to": "backlog", "author": "claude-dev"}, 200)
	var v1, v0 struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "claude-dev"}, 201), &v1)
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "0.9", "author": "claude-dev"}, 201), &v0)
	call(t, srv, "POST", fmt.Sprintf("/api/versions/%d/release", v0.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "PUT", "/api/projects/dor/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	if _, err := st.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}

	var first service.TaskDTO
	json.Unmarshal(rest("/api/tasks", map[string]any{"title": "Родитель", "project": "infra", "type": "epic", "tags": []string{"a"}, "create_labels": true}, 201), &first)

	cases := []struct {
		name string
		body map[string]any
		code int
	}{
		{"empty title", map[string]any{"title": "  ", "project": "infra"}, 400},
		{"long title", map[string]any{"title": strings.Repeat("я", 201), "project": "infra"}, 400},
		{"big description", map[string]any{"title": "a", "project": "infra", "description": strings.Repeat("x", 65*1024)}, 400},
		{"bad priority", map[string]any{"title": "a", "project": "infra", "priority": "urgent"}, 400},
		{"bad start", map[string]any{"title": "a", "project": "infra", "start_date": "2026-13-01"}, 400},
		{"start after due", map[string]any{"title": "a", "project": "infra", "start_date": "2026-12-09", "due": "2026-12-01"}, 400},
		{"bad due", map[string]any{"title": "a", "project": "infra", "due": "завтра"}, 400},
		{"bad estimate", map[string]any{"title": "a", "project": "infra", "estimate": 4}, 400},
		{"bad hours", map[string]any{"title": "a", "project": "infra", "estimate_hours": 10001}, 400},
		{"value 6", map[string]any{"title": "a", "project": "infra", "value": 6}, 400},
		{"status not backlog", map[string]any{"title": "a", "project": "infra", "status": "done"}, 400},
		{"unknown status", map[string]any{"title": "a", "project": "infra", "status": "nope"}, 400},
		{"closed sprint", map[string]any{"title": "a", "project": "infra", "sprint": fmt.Sprint(closed.ID)}, 400},
		{"unknown sprint", map[string]any{"title": "a", "project": "infra", "sprint": "999"}, 404},
		{"archived project", map[string]any{"title": "a", "project": "old"}, 400},
		{"unknown project", map[string]any{"title": "a", "project": "nope"}, 404},
		{"unknown label", map[string]any{"title": "a", "project": "infra", "tags": []string{"nolabel"}}, 400},
		{"unknown parent", map[string]any{"title": "a", "project": "infra", "parent": 9999}, 404},
		{"unknown blocker", map[string]any{"title": "a", "project": "infra", "blocked_by": []int64{9999}}, 404},
		{"unknown type", map[string]any{"title": "a", "project": "infra", "type": "saga"}, 400},
		{"unknown version", map[string]any{"title": "a", "project": "infra", "fix_version": "9.9"}, 404},
		{"ok in sprint", map[string]any{"title": "В спринт @claude-qa", "project": "infra", "sprint": fmt.Sprint(open.ID), "estimate": 5, "priority": "P1", "assignee": "me", "tags": []string{"a", "A"}, "due": "2026-12-08", "start_date": "2026-12-03", "value": 3, "estimate_hours": 2.5}, 201},
		{"ok child", map[string]any{"title": "Ребёнок", "project": "infra", "parent": first.ID, "blocked_by": []int64{first.ID}}, 201},
		{"ok with version", map[string]any{"title": "С версией", "project": "infra", "fix_version": "1.0"}, 201},
		{"released version", map[string]any{"title": "a", "project": "infra", "fix_version": "0.9"}, 400},
		{"sprint dor warn", map[string]any{"title": "DoR", "project": "dor", "sprint": fmt.Sprint(open.ID)}, 201},
		{"sprint dor ack", map[string]any{"title": "DoR", "project": "dor", "sprint": fmt.Sprint(open.ID), "ack_warnings": true}, 201},
		{"bad title and bad due", map[string]any{"title": "", "project": "infra", "due": "завтра"}, 400},
		{"bad status and bad priority", map[string]any{"title": "a", "project": "infra", "status": "done", "priority": "urgent"}, 400},
		{"archived project and bad title", map[string]any{"title": "", "project": "old"}, 400},
		{"ok zero fields", map[string]any{"title": "Нули", "project": "infra", "estimate": 0, "value": 0, "estimate_hours": 0}, 201},
	}
	for _, c := range cases {
		fmt.Fprintf(&out, "## %s\n", c.name)
		rest("/api/tasks", c.body, c.code)
	}
	mcp(map[string]any{"title": "", "project": "infra"})
	mcp(map[string]any{"title": "a", "project": "infra", "value": 6})
	mcp(map[string]any{"title": "a", "project": "infra", "status": "done"})
	mcp(map[string]any{"title": "a", "project": "infra", "sprint": fmt.Sprint(closed.ID)})
	mcp(map[string]any{"title": "a", "project": "old"})
	mcp(map[string]any{"title": "a", "project": "infra", "tags": []string{"nolabel"}})
	mcp(map[string]any{"title": "a", "project": "infra", "due": "завтра"})
	mcp(map[string]any{"title": "Через MCP", "project": "infra", "estimate": 2, "tags": []string{"b"}, "create_labels": true})

	for _, tb := range scenarioTables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	path := filepath.Join("testdata", "golden_create_"+scenarioBackend+".txt")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != out.String() {
		os.WriteFile(path+".got", []byte(out.String()), 0o644)
		t.Fatalf("создание разошлось с эталоном (см. %s.got)", path)
	}
}
