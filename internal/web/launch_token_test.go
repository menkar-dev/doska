package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

type launchEnv struct {
	*runsEnv
	task, run int64
}

func newLaunchEnv(t *testing.T) *launchEnv {
	t.Helper()
	e := &launchEnv{runsEnv: newRunsEnv(t, 5, func(c *Config) { c.IssueSecret = testIssueSecret })}
	if _, err := e.st.CreateProject(context.Background(), store.ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	bot := e.count(t, `SELECT id FROM users WHERE author = 'bot-dev-1'`)
	for _, p := range []string{"infra", "other"} {
		e.admin.want(t, "PUT", "/api/v1/projects/"+p+"/access/members",
			map[string]any{"subject_kind": "user", "subject": fmt.Sprint(bot), "role": "developer"}, 200)
	}
	e.task, e.run = e.launched(t, "bot-dev-1")
	e.must(t, e.run, "claim", map[string]any{"claim": claimA})
	return e
}

func (e *launchEnv) ask(t *testing.T, claim string) (int, string, string) {
	t.Helper()
	code, _, out := e.runsEnv.run(t, e.run, "token", map[string]any{"claim": claim})
	var d struct{ Token, Title string }
	json.Unmarshal([]byte(out), &d)
	return code, d.Token, out
}

func (e *launchEnv) token(t *testing.T) string {
	t.Helper()
	code, tok, out := e.ask(t, claimA)
	if code != 200 || !strings.HasPrefix(tok, "dsa_") || !strings.Contains(out, `"title":"a card"`) {
		t.Fatalf("token: %d %s", code, out)
	}
	return tok
}

func (e *launchEnv) mcp(t *testing.T, token, tool string, args map[string]any) (int, string) {
	t.Helper()
	return mcpRaw(t, e.srv, token, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}})
}

func (e *launchEnv) alive(t *testing.T, token string) bool {
	t.Helper()
	code, _ := mcpRaw(t, e.srv, token, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	return code == 200
}

func TestLaunchTokenActsAsItsAgentInItsProject(t *testing.T) {
	e := newLaunchEnv(t)
	tok := e.token(t)
	foreign := store.Mk(t, e.st, "a foreign card", func(n *store.NewTask) { n.Project = "other" })
	if _, out := e.mcp(t, tok, "add_comment", map[string]any{"id": e.task, "text": "done"}); strings.Contains(out, `"isError":true`) {
		t.Fatal(out)
	}
	if got := e.authors(t, e.task); got != "bot-dev-1" {
		t.Errorf("authors: %q", got)
	}
	refused := map[string]map[string]any{
		"get_task":      {"id": foreign},
		"add_comment":   {"id": foreign, "text": "x"},
		"update_task":   {"id": foreign, "title": "stolen"},
		"create_task":   {"title": "x", "project": "other"},
		"claim_agent":   {"role": "dev"},
		"release_agent": {"name": "bot-dev-1"},
		"create_label":  {"name": "x"},
	}
	for tool, args := range refused {
		if _, out := e.mcp(t, tok, tool, args); !strings.Contains(out, `"isError":true`) {
			t.Errorf("%s passed: %s", tool, out)
		}
	}
	if _, out := e.mcp(t, tok, "add_comment", map[string]any{"id": e.task, "text": "x", "author": "bot-dev-2"}); !strings.Contains(out, "bot-dev-2") || e.authors(t, e.task) != "bot-dev-1" {
		t.Errorf("another name signed: %s", out)
	}
	for tool, args := range map[string]map[string]any{"list_tasks": {}, "search_tasks": {"jql": "project = other"}, "list_projects": {}} {
		if _, out := e.mcp(t, tok, tool, args); strings.Contains(out, "foreign card") || tool == "list_projects" && strings.Contains(out, `\"other\"`) {
			t.Errorf("%s shows another project: %s", tool, out)
		}
	}
	if e.count(t, `SELECT COUNT(*) FROM tasks WHERE project = 'other'`) != 1 {
		t.Error("a task appeared in another project")
	}
	for _, path := range []string{"/api/v1/issues", "/api/v1/agent-tokens/self", "/"} {
		if code, _ := call292(t, e.agentsEnv, tok, "GET", path, ""); code != 403 {
			t.Errorf("%s: %d", path, code)
		}
	}
	// the header of the guard cannot be set by the caller
	if _, out := mcpRaw(t, e.srv, tok, map[string]string{"X-Doska-Launch": "other"}, comment(foreign, "")); !strings.Contains(out, `"isError":true`) {
		t.Errorf("a sent header changed the project: %s", out)
	}
}

func TestLaunchTokenIsForTheHolderOfTheRun(t *testing.T) {
	e := newLaunchEnv(t)
	if code, _, out := e.ask(t, claimB); code != 409 {
		t.Errorf("foreign claim: %d %s", code, out)
	}
	stranger := e.runner(t, "stranger")
	if code, _, out := e.call(t, stranger, "POST", fmt.Sprintf("/api/v1/runner/runs/%d/token", e.run), map[string]any{"claim": claimA}); code != 409 {
		t.Errorf("another runner: %d %s", code, out)
	}
	first := e.token(t)
	second := e.token(t)
	if e.alive(t, first) || !e.alive(t, second) {
		t.Error("a new token must replace the previous one")
	}
}

func TestLaunchTokenDiesWithTheRun(t *testing.T) {
	ends := map[string]func(*testing.T, *launchEnv){
		"finish": func(t *testing.T, e *launchEnv) {
			e.must(t, e.run, "finish", map[string]any{"claim": claimA, "outcome": "done"})
		},
		"stop": func(t *testing.T, e *launchEnv) {
			e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/stop", e.task, e.run), nil, 200)
		},
		"runner revoked": func(t *testing.T, e *launchEnv) {
			e.admin.want(t, "DELETE", fmt.Sprintf("/api/v1/runners/%d", e.count(t, `SELECT MIN(id) FROM runners`)), nil, 200)
		},
		"runner lost": func(t *testing.T, e *launchEnv) { e.advance(5 * time.Minute) },
		"secret rotated": func(t *testing.T, e *launchEnv) {
			if err := e.svc.Agents().RevokeSessions(context.Background(), "another-generation"); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			e := newLaunchEnv(t)
			tok := e.token(t)
			if !e.alive(t, tok) {
				t.Fatal("does not work while the run does")
			}
			end(t, e)
			if e.alive(t, tok) {
				t.Error("still works")
			}
		})
	}
}

func TestLaunchTokenRefusals(t *testing.T) {
	e := newLaunchEnv(t)
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", e.count(t, `SELECT id FROM users WHERE author = 'bot-dev-1'`)),
		map[string]any{"role": "admin"}, 200)
	if code, _, out := e.ask(t, claimA); code != 409 {
		t.Errorf("an administrator agent got a token: %d %s", code, out)
	}
	plain := newRunsEnv(t, 5)
	_, run := plain.launched(t, "bot-dev-1")
	plain.must(t, run, "claim", map[string]any{"claim": claimA})
	if code, _, out := plain.run(t, run, "token", map[string]any{"claim": claimA}); code != 409 || !strings.Contains(out, "err.runs.no_token_secret") {
		t.Errorf("without the issuing secret: %d %s", code, out)
	}
}

func TestLaunchTokenNeedsARoleInTheProject(t *testing.T) {
	e := newLaunchEnv(t)
	bot := e.count(t, `SELECT id FROM users WHERE author = 'bot-dev-1'`)
	e.admin.want(t, "PUT", "/api/v1/projects/infra/access/members",
		map[string]any{"subject_kind": "user", "subject": fmt.Sprint(bot), "role": ""}, 200)
	if code, _, out := e.ask(t, claimA); code != 409 || !strings.Contains(out, "err.runs.token_no_role") {
		t.Fatal(code, out)
	}
}
