package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/web"
)

type realBoard struct {
	t     *testing.T
	srv   *httptest.Server
	hc    *http.Client
	token string
	late  atomic.Int64
	down  atomic.Bool
	drop  atomic.Bool
}

func newRealBoard(t *testing.T) *realBoard {
	t.Helper()
	b := &realBoard{t: t}
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Now().Add(time.Duration(b.late.Load())) }
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "demo", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	svc := service.New(st)
	loop, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	go svc.Runs().Loop(loop, 200*time.Millisecond)
	h, err := web.NewHandler(st, svc, nil, web.Config{AllowedHosts: []string{"*"}, Token: "shared-token-of-the-test", IssueSecret: "issuing-secret-of-the-test"})
	if err != nil {
		t.Fatal(err)
	}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/runner/") {
			if b.down.Load() {
				panic(http.ErrAbortHandler)
			}
			if b.drop.Load() && r.Method == http.MethodPost {
				h.ServeHTTP(httptest.NewRecorder(), r)
				panic(http.ErrAbortHandler)
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { svc.Runs().Close(); b.srv.CloseClientConnections(); b.srv.Close(); st.Close() })
	jar, _ := cookiejar.New(nil)
	b.hc = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := b.hc.PostForm(b.srv.URL+"/login", url.Values{"username": {"owner"}, "password": {"owner-password-1"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	for _, name := range []string{"bot-dev-1", "bot-dev-2"} {
		var u struct{ ID int64 }
		b.person("POST", "/api/v1/users", map[string]any{"kind": "agent", "name": name, "agent_role": "dev"}, &u)
		b.person("PUT", "/api/v1/projects/demo/access/members",
			map[string]any{"subject_kind": "user", "subject": fmt.Sprint(u.ID), "role": "developer"}, nil)
	}
	b.person("PUT", "/api/v1/projects/demo/launch", map[string]any{"enabled": true, "limit": 5}, nil)
	var r struct{ Token string }
	b.person("POST", "/api/v1/projects/demo/runners", map[string]any{"name": "laptop"}, &r)
	b.token = r.Token
	return b
}

func (b *realBoard) person(method, path string, in, out any) {
	b.t.Helper()
	raw, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, b.srv.URL+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	res, err := b.hc.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ = io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		b.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, raw)
	}
	if out != nil {
		json.Unmarshal(raw, out)
	}
}

func (b *realBoard) issue() (id int64) {
	b.t.Helper()
	var i struct{ ID int64 }
	b.person("POST", "/api/v1/issues", map[string]any{"project": "demo", "title": "$(calc) `calc` & calc"}, &i)
	return i.ID
}

func (b *realBoard) launch(id int64, agent string) {
	b.t.Helper()
	b.person("POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"agent": agent}, nil)
}

func (b *realBoard) last(id int64) service.RunDTO {
	b.t.Helper()
	var d struct{ Runs []service.RunDTO }
	b.person("GET", fmt.Sprintf("/api/v1/issues/%d/runs", id), nil, &d)
	if len(d.Runs) == 0 {
		return service.RunDTO{}
	}
	return d.Runs[0]
}

func (b *realBoard) wait(id int64, state string) service.RunDTO {
	b.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if r := b.last(id); r.State == state {
			return r
		}
	}
	b.t.Fatalf("не дождались %s: %+v", state, b.last(id))
	return service.RunDTO{}
}

func (b *realBoard) act(id int64, what string) {
	b.t.Helper()
	b.person("POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/%s", id, b.last(id).ID, what), nil, nil)
}

func (b *bench) startReal(r *realBoard, home Home) func() {
	ctx, cancel := context.WithCancel(context.Background())
	e := newEngine(home, Credential{Board: r.srv.URL, Token: r.token, Agent: b.agent}, log.New(b.log, "", 0))
	e.listenAddr = "127.0.0.1:0"
	e.poll, e.grace = 500*time.Millisecond, 2*time.Second
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := e.Run(ctx); err != nil {
			b.t.Error(err)
		}
	}()
	stop := func() { cancel(); <-done }
	b.stops = append(b.stops, stop)
	return stop
}

func TestRealBoardFromLaunchToOutcome(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.startReal(r, b.h)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("commit") })
	one := r.issue()
	r.launch(one, "bot-dev-1")
	if d := r.wait(one, outDone); d.Note != "branch agent/DEM-1-1, commits: 1" || d.RunningAt == "" {
		t.Errorf("%+v", d)
	}
}

func TestRealBoardTitleOfTheCommit(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.agent = "shared-token-of-the-test"
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("dirty") })
	b.startReal(r, b.h)
	one := r.issue()
	r.launch(one, "bot-dev-1")
	r.wait(one, outFailed)
	if out := testGit(t, b.repo, "log", "-1", "--format=%s", "agent/DEM-1-1"); out != "DEM-1: $(calc) `calc` & calc" {
		t.Errorf("%q", out)
	}
}

func TestRealBoardStopAndRetry(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("hang") })
	b.startReal(r, b.h)
	id := r.issue()
	r.launch(id, "bot-dev-1")
	r.wait(id, "running")
	tick := b.ticks("DEM-1")
	r.act(id, "stop")
	r.wait(id, outStopped)
	b.silent(tick)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("fail") })
	r.act(id, "retry")
	if d := r.wait(id, outFailed); !strings.HasPrefix(d.Note, "exit code 3") {
		t.Errorf("%+v", d)
	}
}

func TestRealBoardLostAnswers(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.startReal(r, b.h)
	r.drop.Store(true)
	id := r.issue()
	r.launch(id, "bot-dev-1")
	r.wait(id, "claimed")
	time.Sleep(time.Second)
	r.drop.Store(false)
	r.wait(id, outDone)
	b.noRecords()
	if n := strings.Count(b.log.String(), "agent started"); n != 1 {
		t.Errorf("агентов поднято: %d", n)
	}
}

func TestRealBoardReplacedWhileOffline(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("hang") })
	b.startReal(r, b.h)
	id := r.issue()
	r.launch(id, "bot-dev-1")
	r.wait(id, "running")
	first := r.last(id).ID
	tick := b.ticks("DEM-1")
	r.down.Store(true)
	r.srv.CloseClientConnections()
	r.late.Store(int64(5 * time.Minute))
	r.wait(id, "lost")
	if !ticking(tick) {
		t.Error("обрыв связи закончил агента")
	}
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("report") })
	r.act(id, "retry")
	r.down.Store(false)
	if d := r.wait(id, outDone); d.ID == first {
		t.Errorf("%+v", d)
	}
	for i := 0; ticking(tick); i++ {
		if i > 30 {
			t.Fatal("прежний агент работает рядом с новым")
		}
	}
	b.noRecords()
}

func TestRealBoardRevoked(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.settings(func(s *Settings) { s.Roles["dev"] = fake("hang") })
	b.startReal(r, b.h)
	id := r.issue()
	r.launch(id, "bot-dev-1")
	r.wait(id, "running")
	tick := b.ticks("DEM-1")
	r.person("DELETE", "/api/v1/runners/1", nil, nil)
	for i := 0; ticking(tick); i++ {
		if i > 120 {
			t.Fatal("агент отозванной программы работает")
		}
	}
}

const agentSecret = "shared-token-of-the-test"

// what a session of Claude Code does with a config file of the bridge
func mcpFromFile(name, tool string, args map[string]any) (string, error) {
	var f mcpFile
	raw, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", err
	}
	s := f.Servers["doska"]
	return mcpAt(s.URL, s.Headers["Authorization"], tool, args)
}

func mcpAt(address, authorization, tool string, args map[string]any) (string, error) {
	method, params := "tools/call", map[string]any{"name": tool, "arguments": args}
	if tool == "" {
		method, params = "tools/list", map[string]any{}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	r, err := http.NewRequest(http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", authorization)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	return fmt.Sprintf("%d %s", res.StatusCode, out), err
}

func TestRealBoardAgentsGoThroughTheBridge(t *testing.T) {
	r, b := newRealBoard(t), newBench(t)
	b.agent = agentSecret
	b.settings(func(s *Settings) {
		s.MaxAgents = 3
		s.Roles["dev"] = fake("board", "{issue}", b.h.mcp())
	})
	b.startReal(r, b.h)
	one, two := r.issue(), r.issue()
	r.launch(one, "bot-dev-1")
	r.launch(two, "bot-dev-2")
	// both are at work at once, each waits for the file
	for _, key := range []string{"DEM-1", "DEM-2"} {
		b.waitFile("board-" + key)
	}
	key, err := b.h.bridgeKey()
	if err != nil {
		t.Fatal(err)
	}
	status, err := b.h.readStatus()
	if err != nil || status.Bridge == "" {
		t.Fatal(status, err)
	}
	if out, err := mcpAt(status.Bridge, "Bearer "+key, "add_comment", map[string]any{"id": one, "text": "from my own session", "author": "bot-dev-2"}); err != nil || strings.Contains(out, `"isError":true`) {
		t.Fatal(out, err)
	}
	os.WriteFile(filepath.Join(b.out, "go"), nil, 0o600)
	first, second := r.wait(one, outDone), r.wait(two, outDone)
	var d struct {
		Log []struct{ Author, Text string }
	}
	r.person("GET", fmt.Sprintf("/api/v1/issues/%d?comments=10", one), nil, &d)
	all, _ := json.Marshal(d)
	for _, want := range []string{`{"Author":"bot-dev-1","Text":"agent of DEM-1"}`, `{"Author":"bot-dev-2","Text":"from my own session"}`} {
		if !strings.Contains(string(all), want) {
			t.Errorf("no %s in %s", want, all)
		}
	}
	for _, x := range []service.RunDTO{first, second} {
		if x.State != outDone {
			t.Error(x)
		}
	}
	var seen fakeReport
	raw, _ := os.ReadFile(filepath.Join(b.out, "board-DEM-1"))
	if err := json.Unmarshal(raw, &seen); err != nil {
		t.Fatal(err)
	}
	handed := strings.Join(append(seen.Args, seen.Env...), "\n")
	for name, secret := range map[string]string{"runner token": r.token, "token of the agents": agentSecret, "local secret of sessions": key, "launch token": "dsa_"} {
		if strings.Contains(handed, secret) || strings.Contains(b.log.String(), secret) {
			t.Errorf("%s got out", name)
		}
	}
	if !strings.Contains(handed, "127.0.0.1,localhost") {
		t.Error("NO_PROXY is not set")
	}
	if left, _ := os.ReadDir(b.h.path("launch")); len(left) != 0 {
		t.Errorf("configs of ended launches are left: %v", left)
	}
}

func TestRealBoardReadToolsAreThoseMarkedReadOnly(t *testing.T) {
	r := newRealBoard(t)
	out, err := mcpAt(r.srv.URL+"/mcp", "Bearer "+agentSecret, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Result struct {
			Tools []struct {
				Name        string
				Annotations struct{ ReadOnlyHint bool }
			}
		}
	}
	_, body, _ := strings.Cut(out, " ")
	if err := json.Unmarshal([]byte(body), &d); err != nil || len(d.Result.Tools) < 20 {
		t.Fatal(out, err)
	}
	for _, x := range d.Result.Tools {
		if readTool(x.Name) && !x.Annotations.ReadOnlyHint {
			t.Errorf("%s writes, but the bridge would repeat it", x.Name)
		}
	}
}

func (b *bench) waitFile(name string) {
	b.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(b.out, name)); err == nil {
			return
		}
	}
	why, _ := os.ReadFile(filepath.Join(b.out, "board-failed"))
	b.t.Fatalf("no %s; %s; log: %s", name, why, b.log.String())
}
