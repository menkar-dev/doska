package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

// invented values
const testIssueSecret = "invented-issuing-secret-0123456789abcdef"

func newSessionEnv(t *testing.T, mod ...func(*Config)) *agentsEnv {
	t.Helper()
	e := newAgentsEnv(t, append([]func(*Config){func(c *Config) {
		c.IssueSecret, c.SharedMode = testIssueSecret, SharedOff
	}}, mod...)...)
	for name, role := range map[string]string{"bot-dev-1": "dev", "bot-dev-2": "dev", "bot-dev-3": "dev", "bot-review-1": "review"} {
		e.member(t, e.agent(t, name, role), "developer")
	}
	return e
}

func (e *agentsEnv) member(t *testing.T, id int64, role string) {
	t.Helper()
	e.admin.want(t, "PUT", "/api/v1/projects/infra/access/members",
		map[string]any{"subject_kind": "user", "subject": strconv.FormatInt(id, 10), "role": role}, 200)
}

func (e *agentsEnv) issue(t *testing.T, secret string, body any) (int, service.IssuedAgentTokenDTO, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, out := do(t, "POST", e.srv.URL+issuePath, string(b), header("Content-Type", "application/json"), header(issueHeader, secret))
	var d service.IssuedAgentTokenDTO
	json.Unmarshal([]byte(out), &d)
	return resp.StatusCode, d, out
}

func (e *agentsEnv) token(t *testing.T, role string) service.IssuedAgentTokenDTO {
	t.Helper()
	code, d, out := e.issue(t, testIssueSecret, map[string]any{"role": role})
	if code != 201 || !strings.HasPrefix(d.Token, "dsa_") || d.Name == "" {
		t.Fatalf("issue: %d %s", code, out)
	}
	return d
}

func call292(t *testing.T, e *agentsEnv, tok, method, path, body string) (int, string) {
	t.Helper()
	opts := []reqOpt{bearer(tok)}
	if body != "" {
		opts = append(opts, header("Content-Type", "application/json"))
	}
	resp, out := do(t, method, e.srv.URL+path, body, opts...)
	return resp.StatusCode, out
}

func (e *agentsEnv) works(t *testing.T, tok string) (rest, mcp int) {
	t.Helper()
	rest, _ = call292(t, e, tok, "GET", "/api/v1/issues", "")
	mcp, _ = mcpRaw(t, e.srv, tok, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	return rest, mcp
}

func (e *agentsEnv) authors(t *testing.T, id int64) string {
	t.Helper()
	rows, err := e.st.DB.Query(`SELECT author FROM entries WHERE task_id = ? AND kind = 'comment' ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return strings.Join(out, ",")
}

func TestAgentTokenIssue(t *testing.T) {
	log := captureLog(t)
	e := newSessionEnv(t)
	a, b := e.token(t, "dev"), e.token(t, "dev")
	if a.Name == b.Name || a.Role != "dev" {
		t.Fatalf("names: %q %q", a.Name, b.Name)
	}
	if rest, mcp := e.works(t, a.Token); rest != 200 || mcp != 200 {
		t.Fatalf("token: rest %d, mcp %d", rest, mcp)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE key = 'au.agent_token_issued'`); n != 2 {
		t.Errorf("journal entries: %d", n)
	}
	secret := a.Token[strings.LastIndexByte(a.Token, '_')+1:]
	if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE args LIKE ? OR text LIKE ?`, "%"+secret+"%", "%"+secret+"%"); n != 0 {
		t.Error("the token is in the journal")
	}
	if n := e.count(t, `SELECT COUNT(*) FROM agent_sessions WHERE hash = ? OR hash = ?`, secret, a.Token); n != 0 {
		t.Error("the token is stored in clear")
	}
	if s := log.String(); strings.Contains(s, secret) || strings.Contains(s, testIssueSecret) {
		t.Error("a secret is in the log")
	}
}

func TestAgentTokenNeedsTheSecret(t *testing.T) {
	log := captureLog(t)
	e := newSessionEnv(t)
	tok := e.token(t, "dev")
	// the secret alone reads nothing, and a token issues nothing
	for _, path := range []string{"/api/v1/issues", "/api/v1/users", "/api/v1/audit", "/"} {
		resp, _ := do(t, "GET", e.srv.URL+path, "", header(issueHeader, testIssueSecret), bearer(testIssueSecret))
		if resp.StatusCode != 401 && resp.StatusCode != 303 {
			t.Errorf("GET %s with the secret: %d", path, resp.StatusCode)
		}
	}
	resp, _ := do(t, "POST", e.srv.URL+issuePath, `{"role":"dev"}`, header("Content-Type", "application/json"), bearer(tok.Token))
	if resp.StatusCode != 401 {
		t.Errorf("a token issued a token: %d", resp.StatusCode)
	}
	limited := 0
	for range issueBurst + 1 {
		code, _, out := e.issue(t, "wrong-secret-wrong-secret-wrong-secret", map[string]any{"role": "dev"})
		if code == http.StatusTooManyRequests {
			limited++
		} else if code != 401 {
			t.Fatalf("wrong secret: %d %s", code, out)
		}
	}
	if limited == 0 {
		t.Error("no rate limit")
	}
	if s := log.String(); strings.Contains(s, "wrong-secret") {
		t.Error("the sent secret is in the log")
	}
}

func TestAgentTokenOnlyForAgents(t *testing.T) {
	e := newSessionEnv(t)
	boss := e.agent(t, "bot-boss", "boss")
	e.admin.want(t, "PATCH", "/api/v1/users/"+strconv.FormatInt(boss, 10), map[string]any{"role": "admin"}, 200)
	for _, body := range []map[string]any{
		{"role": "boss"}, {"role": "boss", "name": "bot-boss"},
		{"role": "dev", "name": "owner"}, {"role": "dev", "name": "bot-review-1"}, {"role": "nobody"},
	} {
		if code, d, out := e.issue(t, testIssueSecret, body); code == 201 || d.Token != "" {
			t.Errorf("%v: %d %s", body, code, out)
		}
	}
	// no secret configured: nothing is issued and nothing already issued works
	off := newSessionEnv(t, func(c *Config) { c.IssueSecret = "" })
	for _, s := range []string{"", testIssueSecret} {
		if code, _, out := off.issue(t, s, map[string]any{"role": "dev"}); code != 401 {
			t.Errorf("issuing is off, yet: %d %s", code, out)
		}
	}
}

func TestAgentTokenDoesNotAdminister(t *testing.T) {
	e := newSessionEnv(t)
	tok := e.token(t, "dev").Token
	for _, c := range [][3]string{
		{"GET", "/settings", ""}, {"GET", "/settings/users", ""}, {"GET", "/settings/workspace", ""}, {"GET", "/", ""},
		{"GET", "/api/v1/users", ""}, {"POST", "/api/v1/users", `{"kind":"agent","name":"bot-x"}`},
		{"GET", "/api/v1/users/1/tokens", ""}, {"POST", "/api/v1/users/1/tokens", `{"name":"x"}`},
		{"POST", "/api/v1/users/1/password", `{"password":"invented-password-1"}`},
		{"POST", "/api/v1/account/password", `{"password":"invented-password-1"}`},
		{"GET", "/api/v1/agents", ""}, {"GET", "/api/v1/admin/legacy-usage", ""}, {"POST", "/api/v1/admin/backup", `{}`},
		{"GET", "/api/v1/audit", ""}, {"POST", "/api/v1/projects", `{"key":"zz","name":"z"}`},
		{"POST", "/api/v1/roles", `{"key":"x","name":"x"}`}, {"PUT", "/api/v1/agents/settings", `{"lease_minutes":5}`},
	} {
		if code, out := call292(t, e, tok, c[0], c[1], c[2]); code != 403 && !strings.Contains(out, "err.users.password_signed_in") {
			t.Errorf("%s %s: %d %.200s", c[0], c[1], code, out)
		}
	}
}

func TestAgentTokenExpiryAndRenewal(t *testing.T) {
	e := newSessionEnv(t, func(c *Config) { c.AgentTokenTTL = time.Hour })
	idle, busy := e.token(t, "dev"), e.token(t, "dev")
	// use renews, silence does not
	for range 3 {
		e.advance(40 * time.Minute)
		if rest, mcp := e.works(t, busy.Token); rest != 200 || mcp != 200 {
			t.Fatalf("used token: %d %d", rest, mcp)
		}
	}
	if rest, mcp := e.works(t, idle.Token); rest != 401 || mcp != 401 {
		t.Fatalf("expired token: %d %d", rest, mcp)
	}
	// the name of the dead token is free, the name of the live one is not
	if code, d, out := e.issue(t, testIssueSecret, map[string]any{"role": "dev", "name": idle.Name}); code != 201 {
		t.Fatalf("name of an expired token: %d %v %s", code, d, out)
	}
	if code, _, _ := e.issue(t, testIssueSecret, map[string]any{"role": "dev", "name": busy.Name}); code != 409 {
		t.Fatalf("name of a live token: %d", code)
	}
	// no renewal past a day
	for range 40 {
		e.advance(40 * time.Minute)
		e.works(t, busy.Token)
	}
	if rest, mcp := e.works(t, busy.Token); rest != 401 || mcp != 401 {
		t.Fatalf("older than a day: %d %d", rest, mcp)
	}
}

func TestAgentTokenRevoke(t *testing.T) {
	e := newSessionEnv(t)
	a, b := e.token(t, "dev"), e.token(t, "dev")
	if code, out := call292(t, e, a.Token, "DELETE", "/api/v1/agent-tokens/self", ""); code != 200 {
		t.Fatalf("revoke: %d %s", code, out)
	}
	if rest, mcp := e.works(t, a.Token); rest != 401 || mcp != 401 {
		t.Fatalf("revoked: %d %d", rest, mcp)
	}
	// an administrator frees the name: the token standing on it dies
	e.admin.want(t, "POST", "/api/v1/agents/release", map[string]any{"name": b.Name}, 200)
	if rest, mcp := e.works(t, b.Token); rest != 401 || mcp != 401 {
		t.Fatalf("released by an administrator: %d %d", rest, mcp)
	}
}

func TestAgentTokenSecretRotation(t *testing.T) {
	e := newSessionEnv(t)
	tok := e.token(t, "dev").Token
	const other = "another-invented-issuing-secret-9876543210"
	restart := func(secret string) *agentsEnv {
		h, err := NewHandler(e.st, e.svc, nil, Config{AllowedHosts: []string{"*"}, IssueSecret: secret})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptestServer(t, h)
		return &agentsEnv{srv: srv, st: e.st, svc: e.svc}
	}
	if rest, mcp := restart(other).works(t, tok); rest != 401 || mcp != 401 {
		t.Fatalf("after the change: %d %d", rest, mcp)
	}
	// what the start does: going back to the old secret revives nothing
	if err := e.svc.Agents().RevokeSessions(t.Context(), service.SecretGen(other)); err != nil {
		t.Fatal(err)
	}
	if rest, mcp := restart(testIssueSecret).works(t, tok); rest != 401 || mcp != 401 {
		t.Fatalf("after changing back: %d %d", rest, mcp)
	}
}

// Two agents of one session: one token, one header, two names.
func TestAgentTokenNames(t *testing.T) {
	e := newSessionEnv(t)
	task := e.task(t)
	s, other := e.token(t, "dev"), e.token(t, "dev")
	rpc := func(tok, name string, args map[string]any) (bool, string) {
		code, out := mcpRaw(t, e.srv, tok, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args}})
		return code == 200 && !strings.Contains(out, `"isError":true`) && !strings.Contains(out, `"error":{`), out
	}
	ok, out := rpc(s.Token, "claim_agent", map[string]any{"role": "review"})
	if !ok || !strings.Contains(out, "bot-review-1") {
		t.Fatalf("claim: %s", out)
	}
	say := func(tok, author string) (bool, string) {
		args := map[string]any{"id": task, "text": "x"}
		if author != "" {
			args["author"] = author
		}
		return rpc(tok, "add_comment", args)
	}
	for _, author := range []string{"", "bot-review-1", s.Name} {
		if ok, out := say(s.Token, author); !ok {
			t.Fatalf("own name %q: %s", author, out)
		}
	}
	for _, author := range []string{other.Name, "owner", "bot-dev-9"} {
		if ok, out := say(s.Token, author); ok {
			t.Errorf("foreign name %q: %s", author, out)
		}
	}
	path := "/api/v1/issues/" + strconv.FormatInt(task, 10) + "/comments"
	if code, out := call292(t, e, s.Token, "POST", path, `{"text":"r","author":"bot-review-1"}`); code != 201 {
		t.Fatalf("REST, second name: %d %s", code, out)
	}
	if code, out := call292(t, e, s.Token, "POST", path+"?author=bot-review-1", `{"text":"r"}`); code != 201 {
		t.Fatalf("REST, second name in the query: %d %s", code, out)
	}
	for _, c := range [][2]string{{path, `{"text":"r","author":"` + other.Name + `"}`}, {path + "?author=" + other.Name, `{"text":"r"}`},
		{path + "?author=bot-review-1", `{"text":"r","author":"` + other.Name + `"}`}} {
		if code, out := call292(t, e, s.Token, "POST", c[0], c[1]); code < 400 {
			t.Errorf("REST, foreign name %v: %d %s", c, code, out)
		}
	}
	want := strings.Join([]string{s.Name, "bot-review-1", s.Name, "bot-review-1", "bot-review-1"}, ",")
	if got := e.authors(t, task); got != want {
		t.Errorf("authors: %s, want %s", got, want)
	}
	// the other session neither takes nor returns these names
	if ok, out := rpc(other.Token, "claim_agent", map[string]any{"role": "review"}); ok {
		t.Errorf("a held name was given out: %s", out)
	}
	if ok, out := rpc(other.Token, "release_agent", map[string]any{"name": "bot-review-1"}); ok {
		t.Errorf("a foreign name was returned: %s", out)
	}
	if ok, out := rpc(s.Token, "release_agent", map[string]any{"name": s.Name}); ok {
		t.Errorf("the token's own name was returned: %s", out)
	}
	if ok, out := rpc(s.Token, "release_agent", map[string]any{"name": "bot-review-1"}); !ok {
		t.Fatalf("release: %s", out)
	}
	if ok, out := say(s.Token, "bot-review-1"); ok {
		t.Errorf("a returned name still signs: %s", out)
	}
}

// The rights are those of the name that signs.
func TestAgentTokenRightsOfTheName(t *testing.T) {
	e := newSessionEnv(t)
	task := e.task(t)
	e.agent(t, "bot-outsider", "outsider")
	s := e.token(t, "dev")
	if code, out := call292(t, e, s.Token, "POST", "/api/v1/agents/claim", `{"role":"outsider"}`); code != 200 {
		t.Fatalf("claim over REST: %d %s", code, out)
	}
	path := "/api/v1/issues/" + strconv.FormatInt(task, 10) + "/comments"
	if code, out := call292(t, e, s.Token, "POST", path, `{"text":"r","author":"bot-outsider"}`); code < 400 {
		t.Errorf("REST: a name without a role in the project wrote: %d %s", code, out)
	}
	_, out := mcpRaw(t, e.srv, s.Token, nil, comment(task, "bot-outsider"))
	if !strings.Contains(out, `"isError":true`) {
		t.Errorf("MCP: a name without a role in the project wrote: %s", out)
	}
	if code, out := call292(t, e, s.Token, "POST", path, `{"text":"r"}`); code != 201 {
		t.Errorf("the token's own name: %d %s", code, out)
	}
}

// The secret holder is never locked out, whatever strangers from the same address spend.
func TestAgentTokenLimiterSparesTheSecret(t *testing.T) {
	l := NewLimiter(2, time.Hour)
	e := newSessionEnv(t, func(c *Config) { c.issueLimiter = l })
	codes := map[int]int{}
	for range 5 {
		code, _, _ := e.issue(t, "wrong-invented-secret", map[string]any{"role": "dev"})
		codes[code]++
	}
	if codes[401] != 2 || codes[429] != 3 {
		t.Fatalf("wrong secrets: %v", codes)
	}
	// and the queue of that address is full
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range slowQueue {
		go l.Slow(ctx, "127.0.0.1", time.Hour)
	}
	for full := false; !full; time.Sleep(time.Millisecond) {
		l.mu.Lock()
		g := l.gates["127.0.0.1"]
		full = g != nil && g.users == slowQueue
		l.mu.Unlock()
	}
	e.token(t, "dev")
}

// What the name of a token becomes after the issue ends the token, or that name of it.
func TestAgentTokenNameChangesLater(t *testing.T) {
	for what, change := range map[string]string{"made an administrator": `role = 'admin'`, "disabled": `disabled_at = '2026-01-01T00:00:00Z'`, "not an agent": `kind = 'human'`} {
		t.Run(what, func(t *testing.T) {
			e := newSessionEnv(t)
			task := e.task(t)
			s := e.token(t, "dev")
			path := "/api/v1/issues/" + strconv.FormatInt(task, 10) + "/comments"
			claim := func() {
				t.Helper()
				if code, out := call292(t, e, s.Token, "POST", "/api/v1/agents/claim", `{"role":"review"}`); code != 200 {
					t.Fatalf("claim: %d %s", code, out)
				}
			}
			claim()
			apply := func(name string) {
				t.Helper()
				if _, err := e.st.DB.Exec(`UPDATE users SET `+change+` WHERE author = ?`, name); err != nil {
					t.Fatal(err)
				}
			}
			mcp := func(author string) (int, string) {
				return mcpRaw(t, e.srv, s.Token, nil, comment(task, author))
			}
			if code, out := mcp("bot-review-1"); code != 200 || strings.Contains(out, `"isError":true`) {
				t.Fatalf("before: %d %s", code, out)
			}

			apply("bot-review-1")
			if code, out := call292(t, e, s.Token, "POST", path, `{"text":"r","author":"bot-review-1"}`); code != 403 {
				t.Errorf("REST, second name: %d %s", code, out)
			}
			if code, out := mcp("bot-review-1"); code != 403 && !strings.Contains(out, `"isError":true`) {
				t.Errorf("MCP, second name: %d %s", code, out)
			}
			if rest, m := e.works(t, s.Token); rest != 200 || m != 200 {
				t.Errorf("the first name lives on: %d %d", rest, m)
			}

			apply(s.Name)
			if rest, m := e.works(t, s.Token); rest != 401 || m != 401 {
				t.Errorf("first name: %d %d", rest, m)
			}
		})
	}
}

// A name claimed later is not kept by the use of the token.
func TestAgentTokenExtraNameLapses(t *testing.T) {
	e := newSessionEnv(t, func(c *Config) { c.AgentTokenTTL = time.Hour })
	s := e.token(t, "dev")
	if code, out := call292(t, e, s.Token, "POST", "/api/v1/agents/claim", `{"role":"review"}`); code != 200 {
		t.Fatalf("claim: %d %s", code, out)
	}
	for range 4 {
		e.advance(40 * time.Minute)
		e.works(t, s.Token)
	}
	if rest, m := e.works(t, s.Token); rest != 200 || m != 200 {
		t.Fatalf("token: %d %d", rest, m)
	}
	if code, _, out := e.issue(t, testIssueSecret, map[string]any{"role": "review"}); code != 201 {
		t.Errorf("the idle name is still held: %d %s", code, out)
	}
}

func httptestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}
