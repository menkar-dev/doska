package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The bridge is the MCP endpoint of the local agents. Each caller has its own local secret, and the bridge
// swaps it for that caller's token of the board, which never leaves this program.

const (
	defaultBridgePort = 8797
	bridgeRequestMax  = 32 << 20
	bridgeAnswerMax   = 64 << 20
	bridgeInFlight    = 32
	unknownFor        = 30 * time.Minute
)

// tokenFunc returns the board token of a caller; stale is one the board has just refused.
type tokenFunc func(ctx context.Context, stale string) (string, error)

type route struct {
	token  tokenFunc
	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// writes whose outcome is unknown: the same call is held back once
	unknown map[[32]byte]time.Time
}

type bridge struct {
	board func() *board
	log   *log.Logger
	ln    net.Listener
	srv   *http.Server
	hosts []string
	slots chan struct{}

	mu     sync.Mutex
	routes map[[32]byte]*route
}

func listenBridge(addr string, b func() *board, l *log.Logger) (*bridge, error) {
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	x := &bridge{board: b, log: l, ln: ln, hosts: []string{"127.0.0.1:" + port, "localhost:" + port},
		slots: make(chan struct{}, bridgeInFlight), routes: map[[32]byte]*route{}}
	x.srv = &http.Server{Handler: x, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: l}
	go x.srv.Serve(ln)
	return x, nil
}

func (x *bridge) url() string { return "http://" + x.hosts[0] + "/mcp" }

func (x *bridge) close() { x.srv.Close() }

// add lets the holder of secret in; the returned func shuts it out and aborts its calls.
func (x *bridge) add(secret string, token tokenFunc) (remove func()) {
	r := &route{token: token, unknown: map[[32]byte]time.Time{}}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	key := sha256.Sum256([]byte(secret))
	x.mu.Lock()
	x.routes[key] = r
	x.mu.Unlock()
	return func() {
		x.mu.Lock()
		delete(x.routes, key)
		x.mu.Unlock()
		r.cancel()
	}
}

func (x *bridge) route(req *http.Request) *route {
	secret := bearer(req.Header.Get("Authorization"))
	if secret == "" {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.routes[sha256.Sum256([]byte(secret))]
}

func bearer(h string) string {
	v, _ := strings.CutPrefix(h, "Bearer ")
	return strings.TrimSpace(v)
}

func (x *bridge) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// A page of a browser can reach this port by a name it controls (DNS rebinding) or directly: it names
	// another Host or sends its Origin. An MCP client does neither.
	if !slices.ContainsFunc(x.hosts, func(h string) bool { return strings.EqualFold(h, req.Host) }) ||
		len(req.Header.Values("Origin")) > 0 || len(req.Header.Values("Sec-Fetch-Site")) > 0 {
		http.Error(w, "403: the bridge takes no requests of web pages", http.StatusForbidden)
		return
	}
	if req.URL.EscapedPath() != "/mcp" {
		http.NotFound(w, req)
		return
	}
	r := x.route(req)
	if r == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="doska-runner"`)
		http.Error(w, "401: the local secret of the bridge is required (doska-runner connect)", http.StatusUnauthorized)
		return
	}
	switch req.Method {
	case http.MethodGet, http.MethodPost, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "405", http.StatusMethodNotAllowed)
		return
	}
	select {
	case x.slots <- struct{}{}:
		defer func() { <-x.slots }()
	default:
		http.Error(w, "503: Not sent: too many calls at once through the bridge. Nothing was done; repeat.", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, bridgeRequestMax))
	if err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			http.Error(w, "413: the request is too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "400: the request was not read", http.StatusBadRequest)
		return
	}
	call := readCall(req.Method, body)
	if r.held(call.writes) {
		call.fail(w, "Not sent: the same call was made before and the connection broke, so it is unknown whether it was done. "+
			"Read the issue first (get_task). If it was not done, send the same call once more and it goes through.")
		return
	}
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	defer context.AfterFunc(r.ctx, cancel)()
	x.forward(ctx, w, req, r, body, call)
}

func (r *route) held(writes [][32]byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := false
	for _, k := range writes {
		if at, ok := r.unknown[k]; ok {
			delete(r.unknown, k)
			found = found || time.Since(at) < unknownFor
		}
	}
	return found
}

func (r *route) remember(writes [][32]byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, at := range r.unknown {
		if time.Since(at) >= unknownFor {
			delete(r.unknown, k)
		}
	}
	for _, k := range writes {
		r.unknown[k] = time.Now()
	}
}

// Headers of the caller the board gets; its Authorization is replaced, everything else stays here.
var forwarded = []string{"Accept", "Accept-Language", "Content-Type", "Last-Event-Id", "Mcp-Protocol-Version", "Mcp-Session-Id",
	"User-Agent", "X-Doska-Tools"}

func (x *bridge) send(ctx context.Context, req *http.Request, token string, body []byte) (res *http.Response, sent bool, err error) {
	b := x.board()
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { wrote.Store(true) }})
	address := b.base + "/mcp"
	if req.URL.RawQuery != "" {
		address += "?" + req.URL.RawQuery
	}
	out, err := http.NewRequestWithContext(ctx, req.Method, address, bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	for _, h := range forwarded {
		if v := req.Header.Values(h); len(v) > 0 {
			out.Header[http.CanonicalHeaderKey(h)] = v
		}
	}
	// the transport must not replay a body by itself
	out.GetBody = nil
	out.Header.Set("Authorization", "Bearer "+token)
	res, err = b.bridge.Do(out)
	return res, wrote.Load(), err
}

func (x *bridge) forward(ctx context.Context, w http.ResponseWriter, req *http.Request, r *route, body []byte, call call) {
	token, err := r.token(ctx, "")
	if err != nil {
		call.fail(w, "Not sent: "+err.Error()+". Nothing was done.")
		return
	}
	for attempt, renewed := 0, false; ; {
		res, sent, err := x.send(ctx, req, token, body)
		if err == nil && res.StatusCode == http.StatusUnauthorized && !renewed {
			// refused before anything ran, so sending again is safe
			renewed = true
			next, terr := r.token(ctx, token)
			if terr == nil && next != token {
				res.Body.Close()
				token = next
				continue
			}
			if terr != nil {
				res.Body.Close()
				call.fail(w, "Not done: the board refused the token and gives no new one: "+terr.Error()+".")
				return
			}
		}
		lost := ""
		var answer []byte
		switch {
		case err == nil && res.StatusCode == http.StatusUnauthorized:
			res.Body.Close()
			call.fail(w, "Not done: the board refuses the token. For your own session run doska-runner login; a launch may be over.")
			return
		case err != nil && !sent:
			call.fail(w, "Not sent: "+plainErr(err).Error()+". Nothing was done; repeat when the connection is back.")
			return
		case err != nil:
			lost = plainErr(err).Error()
		case res.StatusCode >= http.StatusInternalServerError:
			res.Body.Close()
			lost = fmt.Sprintf("the board answered %d", res.StatusCode)
		case strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream"):
			x.stream(w, res, r, call)
			return
		default:
			answer, err = io.ReadAll(io.LimitReader(res.Body, bridgeAnswerMax+1))
			res.Body.Close()
			if err != nil || len(answer) > bridgeAnswerMax {
				lost = "the answer of the board was cut off"
			}
		}
		if lost == "" {
			copyHeader(w, res)
			w.WriteHeader(res.StatusCode)
			_, err = w.Write(answer)
			if len(call.writes) > 0 {
				// done on the board, but the caller may never learn it
				if err == nil {
					err = http.NewResponseController(w).Flush()
				}
				if err != nil {
					r.remember(call.writes)
				}
			}
			return
		}
		if len(call.writes) > 0 {
			r.remember(call.writes)
			x.log.Printf("bridge: a write with an unknown outcome: %s", lost)
			call.fail(w, "UNKNOWN whether it was done: "+lost+". Do not repeat it blindly: read the issue first (get_task). "+
				"An identical call is held back once.")
			return
		}
		if attempt > 0 || ctx.Err() != nil {
			call.fail(w, "No answer: "+lost+". This call changes nothing on the board; repeat it later.")
			return
		}
		attempt++
	}
}

func copyHeader(w http.ResponseWriter, res *http.Response) {
	for k, v := range res.Header {
		switch k {
		case "Connection", "Keep-Alive", "Transfer-Encoding", "Upgrade", "Trailer", "Set-Cookie", "Content-Length",
			"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials":
		default:
			w.Header()[k] = v
		}
	}
}

func (x *bridge) stream(w http.ResponseWriter, res *http.Response, r *route, call call) {
	defer res.Body.Close()
	copyHeader(w, res)
	w.WriteHeader(res.StatusCode)
	rc := http.NewResponseController(w)
	// the read timeout of the server would cut a long stream
	rc.SetReadDeadline(time.Time{})
	rc.Flush()
	buf := make([]byte, 32<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				r.remember(call.writes)
				return
			}
			rc.Flush()
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			// a broken stream must not look like a finished one
			r.remember(call.writes)
			panic(http.ErrAbortHandler)
		}
	}
}

// What the bridge needs to know of a JSON-RPC body: whom to answer on a failure and which calls write.
type call struct {
	batch  bool
	asks   []asked
	writes [][32]byte
}

type asked struct {
	id   json.RawMessage
	tool bool
}

// readTool reports whether a tool of the board only reads; an unknown one counts as writing.
func readTool(name string) bool {
	for _, p := range []string{"get_", "list_", "search_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return name == "jql_suggest" || name == "command_suggest"
}

func readCall(method string, body []byte) call {
	var c call
	if method != http.MethodPost {
		return c
	}
	var messages []json.RawMessage
	if json.Unmarshal(body, &messages) == nil {
		c.batch = true
	} else {
		messages = []json.RawMessage{body}
	}
	for _, m := range messages {
		var in struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string `json:"name"`
				Arguments any    `json:"arguments"`
			} `json:"params"`
		}
		d := json.NewDecoder(bytes.NewReader(m))
		d.UseNumber()
		if d.Decode(&in) != nil {
			// the board will refuse it; counted as a write in case it does not
			c.writes = append(c.writes, sha256.Sum256(m))
			continue
		}
		tool := in.Method == "tools/call"
		if len(in.ID) > 0 && in.Method != "" {
			c.asks = append(c.asks, asked{in.ID, tool})
		}
		if tool && !readTool(in.Params.Name) {
			// keys sorted by Marshal: the same call with a new id is the same key
			args, _ := json.Marshal(in.Params.Arguments)
			c.writes = append(c.writes, sha256.Sum256(append([]byte(in.Params.Name+"\x00"), args...)))
		}
	}
	return c
}

// fail answers in the protocol, so the agent reads the reason instead of a broken connection.
func (c call) fail(w http.ResponseWriter, text string) {
	var out []any
	for _, a := range c.asks {
		m := map[string]any{"jsonrpc": "2.0", "id": a.id}
		if a.tool {
			m["result"] = map[string]any{"isError": true, "content": []any{map[string]string{"type": "text", "text": text}}}
		} else {
			m["error"] = map[string]any{"code": -32000, "message": text}
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		http.Error(w, text, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if c.batch {
		json.NewEncoder(w).Encode(out)
		return
	}
	json.NewEncoder(w).Encode(out[0])
}
