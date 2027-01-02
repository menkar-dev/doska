package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type upstream struct {
	mu   sync.Mutex
	srv  *httptest.Server
	got  []*http.Request
	does func(http.ResponseWriter, *http.Request, int)
}

func (u *upstream) calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.got)
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	u.mu.Lock()
	u.got = append(u.got, r.Clone(context.Background()))
	n, does := len(u.got), u.does
	u.mu.Unlock()
	if does != nil {
		does(w, r, n)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Mcp-Session-Id", "s-1")
	w.Header().Set("Set-Cookie", "a=b")
	io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
}

type testBridge struct {
	*bridge
	t     *testing.T
	board *board
	log   *syncBuf
}

func newTestBridge(t *testing.T, address string) *testBridge {
	t.Helper()
	b := &testBridge{t: t, board: newBoard(Credential{Board: address}), log: &syncBuf{}}
	x, err := listenBridge("127.0.0.1:0", func() *board { return b.board }, log.New(b.log, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.close)
	b.bridge = x
	return b
}

func (b *testBridge) open(secret, token string) func() {
	return b.add(secret, func(context.Context, string) (string, error) { return token, nil })
}

func (b *testBridge) do(method, path, body string, change func(*http.Request)) (*http.Response, string) {
	b.t.Helper()
	r, err := http.NewRequest(method, strings.TrimSuffix(b.url(), "/mcp")+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer local-secret")
	r.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(r)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, string(out)
}

func toolCall(id int, name, args string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, args)
}

func TestBridgeRefusesStrangers(t *testing.T) {
	u := &upstream{}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.open("local-secret", "board-token")
	if !strings.HasPrefix(b.url(), "http://127.0.0.1:") {
		t.Fatal(b.url())
	}
	for name, c := range map[string]struct {
		change func(*http.Request)
		path   string
		status int
	}{
		"no secret":     {func(r *http.Request) { r.Header.Del("Authorization") }, "/mcp", 401},
		"wrong secret":  {func(r *http.Request) { r.Header.Set("Authorization", "Bearer guess") }, "/mcp", 401},
		"board token":   {func(r *http.Request) { r.Header.Set("Authorization", "Bearer board-token") }, "/mcp", 401},
		"a page":        {func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, "/mcp", 403},
		"opaque origin": {func(r *http.Request) { r.Header.Set("Origin", "null") }, "/mcp", 403},
		"own origin":    {func(r *http.Request) { r.Header.Set("Origin", "http://"+r.URL.Host) }, "/mcp", 403},
		"a browser":     {func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, "/mcp", 403},
		"rebinding":     {func(r *http.Request) { r.Host = "evil.example:" + r.URL.Port() }, "/mcp", 403},
		"other port":    {func(r *http.Request) { r.Host = "127.0.0.1:1" }, "/mcp", 403},
		"other path":    {nil, "/api/v1/issues", 404},
	} {
		if res, _ := b.do("POST", c.path, toolCall(1, "add_comment", `{}`), c.change); res.StatusCode != c.status || res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	if res, _ := b.do("OPTIONS", "/mcp", "", nil); res.StatusCode != 405 {
		t.Errorf("OPTIONS: %d", res.StatusCode)
	}
	if res, _ := b.do("POST", "/mcp", strings.Repeat("x", bridgeRequestMax+1), nil); res.StatusCode != 413 {
		t.Errorf("big body: %d", res.StatusCode)
	}
	if u.calls() != 0 {
		t.Errorf("%d requests reached the board", u.calls())
	}
}

func TestBridgePassesThroughAndSwapsTheToken(t *testing.T) {
	u := &upstream{}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.open("local-secret", "token-of-the-session")
	closeOne := b.open("secret-one", "token-one")
	res, _ := b.do("POST", "/mcp?tools=dev", toolCall(1, "get_task", `{"id":1}`), func(r *http.Request) {
		r.Header.Set("X-Doska-Tools", "dev")
		r.Header.Set("Mcp-Session-Id", "s-0")
		r.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		r.Header.Set("Cookie", "c=1")
		r.Header.Set("X-Doska-Launch", "other")
	})
	if res.Header.Get("Mcp-Session-Id") != "s-1" || res.Header.Get("Set-Cookie") != "" {
		t.Errorf("answer headers: %v", res.Header)
	}
	got := u.got[0]
	for k, want := range map[string]string{"Authorization": "Bearer token-of-the-session", "X-Doska-Tools": "dev", "Mcp-Session-Id": "s-0",
		"Mcp-Protocol-Version": "2025-06-18", "Cookie": "", "X-Doska-Launch": ""} {
		if got.Header.Get(k) != want {
			t.Errorf("%s: %q", k, got.Header.Get(k))
		}
	}
	if got.URL.Path != "/mcp" || got.URL.RawQuery != "tools=dev" {
		t.Errorf("address: %s", got.URL)
	}
	one := func(r *http.Request) { r.Header.Set("Authorization", "Bearer secret-one") }
	b.do("POST", "/mcp", toolCall(1, "get_task", `{}`), one)
	if a := u.got[1].Header.Get("Authorization"); a != "Bearer token-one" {
		t.Errorf("second caller: %q", a)
	}
	closeOne()
	if res, _ := b.do("POST", "/mcp", toolCall(1, "get_task", `{}`), one); res.StatusCode != 401 {
		t.Errorf("a closed way still opens: %d", res.StatusCode)
	}
}

func TestBridgeStreamsAsTheBoardWrites(t *testing.T) {
	release := make(chan struct{})
	u := &upstream{does: func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		http.NewResponseController(w).Flush()
		<-release
		io.WriteString(w, "data: second\n\n")
	}}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.open("local-secret", "board-token")
	r, _ := http.NewRequest("GET", b.url(), nil)
	r.Header.Set("Authorization", "Bearer local-secret")
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	in := bufio.NewReader(res.Body)
	if line, err := in.ReadString('\n'); err != nil || line != "data: first\n" {
		t.Fatal(line, err)
	}
	close(release)
	if rest, _ := io.ReadAll(in); !strings.Contains(string(rest), "data: second") {
		t.Errorf("%q", rest)
	}
}

type answer struct {
	ID     int `json:"id"`
	Result struct {
		IsError bool `json:"isError"`
		Content []struct{ Text string }
	}
}

func says(t *testing.T, body string) (bool, string) {
	t.Helper()
	var a answer
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	if len(a.Result.Content) == 0 {
		return a.Result.IsError, ""
	}
	return a.Result.IsError, a.Result.Content[0].Text
}

func TestBridgeNeverRepeatsAWriteByItself(t *testing.T) {
	broken := true
	u := &upstream{}
	u.does = func(w http.ResponseWriter, _ *http.Request, _ int) {
		if broken {
			panic(http.ErrAbortHandler)
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":9,"result":{}}`)
	}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.open("local-secret", "board-token")
	_, out := b.do("POST", "/mcp", toolCall(1, "add_comment", `{"id":1,"text":"a"}`), nil)
	if failed, text := says(t, out); !failed || !strings.HasPrefix(text, "UNKNOWN") || u.calls() != 1 {
		t.Fatal(u.calls(), out)
	}
	broken = false
	// a new JSON-RPC id and another order of keys: still the same call
	_, out = b.do("POST", "/mcp", toolCall(2, "add_comment", `{"text":"a","id":1}`), nil)
	if failed, text := says(t, out); !failed || !strings.Contains(text, "same call") || u.calls() != 1 {
		t.Fatal(u.calls(), out)
	}
	if _, out = b.do("POST", "/mcp", toolCall(3, "add_comment", `{"id":1,"text":"b"}`), nil); u.calls() != 2 {
		t.Fatal("another call was held", out)
	}
	if _, out = b.do("POST", "/mcp", toolCall(4, "add_comment", `{"id":1,"text":"a"}`), nil); u.calls() != 3 {
		t.Fatal("sent on purpose, but held", out)
	}
}

func TestBridgeOnAFailingBoard(t *testing.T) {
	u := &upstream{}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.open("local-secret", "board-token")

	u.does = func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			panic(http.ErrAbortHandler)
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}
	_, out := b.do("POST", "/mcp", toolCall(1, "get_task", `{}`), nil)
	if failed, _ := says(t, out); failed || u.calls() != 2 {
		t.Errorf("a read is repeated: %d %s", u.calls(), out)
	}

	u.got, u.does = nil, func(w http.ResponseWriter, _ *http.Request, _ int) { http.Error(w, "nginx", 502) }
	_, out = b.do("POST", "/mcp", toolCall(1, "update_task", `{"id":1}`), nil)
	if failed, text := says(t, out); !failed || !strings.HasPrefix(text, "UNKNOWN") || u.calls() != 1 {
		t.Errorf("502 on a write: %d %s", u.calls(), out)
	}

	u.got, u.does = nil, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, `{"jsonrpc"`)
	}
	_, out = b.do("POST", "/mcp", toolCall(1, "create_task", `{"title":"a"}`), nil)
	if failed, text := says(t, out); !failed || !strings.HasPrefix(text, "UNKNOWN") {
		t.Errorf("a cut answer: %s", out)
	}

	u.srv.Close()
	b.board.bridge.CloseIdleConnections()
	_, out = b.do("POST", "/mcp", toolCall(1, "add_comment", `{"id":2}`), nil)
	if failed, text := says(t, out); !failed || !strings.HasPrefix(text, "Not sent") {
		t.Errorf("no connection: %s", out)
	}
	_, out = b.do("POST", "/mcp", `[`+toolCall(1, "add_comment", `{"id":3}`)+`,{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`, nil)
	if !strings.HasPrefix(out, "[") || !strings.Contains(out, `"error"`) {
		t.Errorf("batch: %s", out)
	}
	if res, _ := b.do("GET", "/mcp", "", nil); res.StatusCode != 502 {
		t.Errorf("GET: %d", res.StatusCode)
	}
	if strings.Contains(b.log.String(), "board-token") || strings.Contains(b.log.String(), "local-secret") {
		t.Error(b.log.String())
	}
}

func TestBridgeRenewsARefusedToken(t *testing.T) {
	u := &upstream{}
	u.does = func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Header.Get("Authorization") != "Bearer new" {
			http.Error(w, "no", 401)
			return
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.add("local-secret", func(_ context.Context, stale string) (string, error) {
		if stale == "old" {
			return "new", nil
		}
		return "old", nil
	})
	_, out := b.do("POST", "/mcp", toolCall(1, "add_comment", `{}`), nil)
	if failed, _ := says(t, out); failed || u.calls() != 2 {
		t.Error(u.calls(), out)
	}
}

func TestBridgeVerifiesTheCertificate(t *testing.T) {
	u := &upstream{}
	u.srv = httptest.NewTLSServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	// the certificate is checked here, not the speed of the machine
	b.board.bridge.Transport.(*http.Transport).TLSHandshakeTimeout = time.Minute
	b.open("local-secret", "board-token")
	_, out := b.do("POST", "/mcp", toolCall(1, "add_comment", `{}`), nil)
	if failed, text := says(t, out); !failed || !strings.HasPrefix(text, "Not sent") || !strings.Contains(text, "certificate") || u.calls() != 0 {
		t.Error(u.calls(), out)
	}
}

func TestProxyIsNotUsedForTheBridge(t *testing.T) {
	got := noProxyLocal([]string{"NO_PROXY=corp.example", "PATH=x"})
	if s := strings.Join(got, "\n"); !strings.Contains(s, "NO_PROXY=corp.example,127.0.0.1,localhost") {
		t.Error(s)
	}
}

type deafWriter struct{ http.ResponseWriter }

func (deafWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestBridgeRemembersAWriteItsCallerNeverGot(t *testing.T) {
	u := &upstream{}
	u.srv = httptest.NewServer(u)
	defer u.srv.Close()
	b := newTestBridge(t, u.srv.URL)
	b.open("local-secret", "board-token")
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(toolCall(1, "add_comment", `{"id":1}`)))
	req.Host = b.hosts[0]
	req.Header.Set("Authorization", "Bearer local-secret")
	b.ServeHTTP(deafWriter{httptest.NewRecorder()}, req)
	_, out := b.do("POST", "/mcp", toolCall(2, "add_comment", `{"id":1}`), nil)
	if failed, text := says(t, out); !failed || !strings.Contains(text, "same call") || u.calls() != 1 {
		t.Fatal(u.calls(), out)
	}
}

func TestBridgeWaitsForItsPort(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := Home{Dir: t.TempDir()}
	e := newEngine(h, Credential{}, log.New(io.Discard, "", 0))
	e.listenAddr = busy.Addr().String()
	time.AfterFunc(500*time.Millisecond, func() { busy.Close() })
	e.openBridge(context.Background())
	if e.bridge == nil {
		t.Fatal("the port was freed, but the bridge did not start")
	}
	e.bridge.close()
}
