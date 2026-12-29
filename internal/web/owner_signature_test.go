package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Новая доска и доска, заведённая раньше: подпись берётся из строки owner.
func TestOwnerSignature(t *testing.T) {
	for _, sig := range []string{"owner", issue.LegacyOwnerAuthor} {
		t.Run(sig, func(t *testing.T) { checkOwnerSignature(t, sig) })
	}
}

func checkOwnerSignature(t *testing.T, sig string) {
	ctx := context.Background()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { issue.SetOwner(issue.DefaultOwnerAuthor); st.Close() })
	if store.Owner() != "owner" {
		t.Fatalf("подпись новой доски: %q", store.Owner())
	}
	if sig != "owner" {
		store.MustExec(t, st.DB, `UPDATE users SET author = '`+sig+`' WHERE kind = 'owner'`)
		store.Must(t, st.EnsureOwner(ctx))
	}
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, Config{noAuth: true, AllowedHosts: []string{"*"}, HealthSecret: testHealthSecret})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	for _, who := range []string{"me", "owner", sig} {
		var task service.TaskDTO
		json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "assignee": who, "author": "claude-a"}, 201), &task)
		if task.Assignee != sig {
			t.Fatalf("исполнитель %q записан как %q", who, task.Assignee)
		}
	}
	out := call(t, srv, "POST", "/api/tasks/1/comments", map[string]any{"text": "готово", "author": "owner"}, 201)
	if !strings.Contains(string(out), `"author":"`+sig+`"`) {
		t.Fatalf("подпись комментария: %s", out)
	}
	call(t, srv, "POST", "/api/tasks/2/comments", map[string]any{"text": "@" + sig + " взгляни", "author": "claude-a"}, 201)
	call(t, srv, "POST", "/api/tasks/3/comments", map[string]any{"text": "@owner взгляни", "author": "claude-a"}, 201)
	inbox := string(call(t, srv, "GET", "/api/notifications?who="+url.QueryEscape(sig), nil, 200))
	for _, want := range []string{"@" + sig + " взгляни", "@owner взгляни"} {
		if !strings.Contains(inbox, want) {
			t.Errorf("упоминание %q не дошло: %s", want, inbox)
		}
	}
	for _, q := range []string{"assignee = owner", "assignee = " + sig, "assignee = me", "assignee = currentUser()"} {
		var found struct {
			Items []service.TaskDTO `json:"items"`
		}
		out := call(t, srv, "GET", "/api/tasks?jql="+url.QueryEscape(q), nil, 200)
		if json.Unmarshal(out, &found); len(found.Items) != 3 {
			t.Errorf("%s: %s", q, out)
		}
	}
	for _, a := range []string{"owner", sig, issue.LegacyOwnerAuthor} {
		txt, bad := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment", "arguments": map[string]any{"id": 1, "text": "x", "author": a}}))
		if !bad {
			t.Errorf("MCP принял автора %q: %s", a, txt)
		}
	}
	txt, bad := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"assignee": "owner"}}))
	if bad || !slices.Contains(strings.Fields(strings.ReplaceAll(txt, `"`, " ")), sig) {
		t.Errorf("MCP list_tasks assignee=owner: %s", txt)
	}
	for _, name := range []string{"owner", "me", sig, issue.LegacyOwnerAuthor, "Владелец"} {
		if _, err := issue.CreateAgent(ctx, st.UserUnits(), name, "", ""); !errors.Is(err, i18n.ErrConflict) {
			t.Errorf("агент %q заведён: %v", name, err)
		}
	}
}

func TestStatusTimeAndGitWithoutServer(t *testing.T) {
	srv := newTestServer(t)
	_, page := do(t, "GET", srv.URL+"/status", "")
	if !regexp.MustCompile(`<time datetime="\d{4}-\d\d-\d\dT[^"]+Z" title="[^"]+Z">[A-Z][a-z]{2} `).MatchString(page) {
		t.Error("статус: время не в общем виде")
	}
	_, page = do(t, "GET", srv.URL+"/settings/projects/infra", "")
	if !strings.Contains(page, "The repository is elsewhere, or a branch not pushed yet") || strings.Contains(page, "Not on Git") {
		t.Error("настройки Git без сервера")
	}
}
