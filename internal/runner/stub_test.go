package runner

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "dsr_abc123_00112233445566778899aabbccddeeff"

// stubRun — запуск у заглушки.
type stubRun struct {
	run
	Claim, Outcome, Reason, Note string
	Claims, Beats, Finishes      int
	WasRunning                   bool
	Next                         string // агент без имени получает его при взятии
}

// stub — договор docs/agent-launch.md в памяти, с обрывами по заказу.
type stub struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex

	list    []*stubRun
	streams map[int]chan string
	next    int
	opened  int

	down     bool           // соединение рвётся до обработки
	lose     map[string]int // действие -> сколько ответов потерять уже после обработки
	protocol int            // версия договора в hello
	odd      int            // отказ в форме доски, который о запуске ничего не решает
	revoked  bool           // токен отозван
	stray    int            // код без тела доски: так отвечает прокси во время выката
	defers   []string
	auths    map[string]bool
	limit    int
}

func newStub(t *testing.T) *stub {
	s := &stub{t: t, streams: map[int]chan string{}, lose: map[string]int{}, auths: map[string]bool{}, limit: 20}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		s.breakStreams("bye")
		s.srv.CloseClientConnections()
		s.srv.Close()
	})
	return s
}

func (s *stub) add(id int64, key, role, agent string) *stubRun {
	s.mu.Lock()
	r := &stubRun{run: run{ID: id, Issue: key, Project: "demo", Role: role, Agent: agent, State: stateQueued}}
	s.list = append(s.list, r)
	s.mu.Unlock()
	s.wake()
	return r
}

func (s *stub) wake() { s.breakStreams("wake") }

func (s *stub) breakStreams(event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.streams {
		select {
		case c <- event:
		default:
		}
	}
}

func (s *stub) set(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *stub) get(r *stubRun) stubRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *r
}

// wait ждёт состояния запуска.
func (s *stub) wait(r *stubRun, what string, ok func(stubRun) bool) stubRun {
	s.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if v := s.get(r); ok(v) {
			return v
		}
	}
	s.t.Fatalf("не дождались «%s»: %+v", what, s.get(r))
	return stubRun{}
}

func (s *stub) waitState(r *stubRun, state string) stubRun {
	s.t.Helper()
	return s.wait(r, state, func(v stubRun) bool { return v.State == state })
}

// reopened ждёт, что поток открывали уже n раз.
func (s *stub) reopened(n int) {
	s.t.Helper()
	for i := 0; i < 1000; i++ {
		s.mu.Lock()
		ok := s.opened >= n
		s.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("поток не открыт %d раз", n)
}

func (s *stub) stop(r *stubRun) {
	s.set(func() {
		if r.State == stateQueued {
			r.State = outStopped
		} else {
			r.State = stateStopping
		}
	})
	s.wake()
}

// say409 — отказ в форме доски.
func say409(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": "refused " + code, "code": code})
}

// hostileTitle — название, которое хотело бы стать параметром git, второй строкой и подписью.
const hostileTitle = "--amend $(calc) \"x\"\n\nCo-authored-by: someone <s@example.com>"

func (s *stub) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	down, revoked, stray, odd := s.down, s.revoked, s.stray, s.odd
	s.auths[r.Header.Get("Authorization")] = true
	s.mu.Unlock()
	switch {
	case down:
		panic(http.ErrAbortHandler)
	case stray != 0:
		http.Error(w, "<html>nginx</html>", stray)
		return
	case odd != 0:
		w.Header().Set("Retry-After", "1")
		say409(w, odd, "err.runs.odd")
		return
	case r.Method == http.MethodPost && r.Header.Get("Content-Type") != "application/json":
		say409(w, http.StatusUnsupportedMediaType, "err.body.type")
		return
	case r.URL.Path == "/api/v1/projects":
		if r.Header.Get("Authorization") != "Bearer dsk_good" {
			say409(w, http.StatusUnauthorized, "err.auth.token")
		}
		return
	case strings.HasPrefix(r.URL.Path, "/api/v1/issues/") && r.Header.Get("Authorization") == "Bearer dsk_good":
		json.NewEncoder(w).Encode(map[string]string{"title": hostileTitle})
		return
	case revoked || r.Header.Get("Authorization") != "Bearer "+testToken:
		say409(w, http.StatusUnauthorized, "err.runs.token")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/runner/")
	if path == "stream" {
		s.stream(w, r)
		return
	}
	var in struct {
		Claim, Outcome, Reason string
		Running                bool
	}
	if r.Method == http.MethodPost {
		json.NewDecoder(r.Body).Decode(&in)
	}
	s.mu.Lock()
	var out any = map[string]any{"ok": true}
	code, action := "", path
	if path == "runs" {
		out = s.runsLocked()
	} else {
		p := strings.Split(path, "/")
		id, _ := strconv.ParseInt(p[1], 10, 64)
		action = p[2]
		var x *stubRun
		for _, y := range s.list {
			if y.ID == id {
				x = y
			}
		}
		out, code = s.act(x, action, in.Claim, in.Outcome, in.Reason, in.Running)
	}
	lost := s.lose[action] > 0
	if lost {
		s.lose[action]--
	}
	s.mu.Unlock()
	if lost {
		panic(http.ErrAbortHandler)
	}
	if code != "" {
		say409(w, http.StatusConflict, code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *stub) runsLocked() any {
	runs, busy := []run{}, 0
	for _, r := range s.list {
		if r.State == "claimed" || r.State == "running" || r.State == stateStopping {
			busy++
		}
	}
	for _, r := range s.list {
		v := r.run
		v.Mine = r.Claim != "" && (v.State == "claimed" || v.State == "running" || v.State == stateStopping)
		if v.Mine || v.State == stateQueued && busy < s.limit {
			runs = append(runs, v)
		}
	}
	return map[string]any{"runs": runs, "lease_seconds": 3, "heartbeat_seconds": 1}
}

func (s *stub) act(x *stubRun, action, claim, outcome, reason string, running bool) (any, string) {
	if x == nil {
		return nil, "err.nf.run"
	}
	held := x.State == "claimed" || x.State == "running" || x.State == stateStopping
	switch action {
	case "claim":
		x.Claims++
		if held && x.Claim == claim {
			return x.run, ""
		}
		if x.State != stateQueued {
			return nil, "err.runs.taken"
		}
		x.Claim, x.State = claim, "claimed"
		if x.Agent == "" {
			x.Agent = x.Next
		}
	case "defer":
		x.Note = reason
		s.defers = append(s.defers, fmt.Sprintf("%s: %s", x.Issue, reason))
	case "heartbeat":
		if x.Claim != claim {
			return nil, "err.runs.not_yours"
		}
		if x.State == "lost" {
			x.State = "claimed"
			held = true
		}
		if !held {
			return nil, "err.runs.ended"
		}
		x.Beats++
		if running && x.State == "claimed" {
			x.State, x.WasRunning = "running", true
		}
	case "finish":
		if x.Claim != claim {
			return nil, "err.runs.not_yours"
		}
		x.Finishes++
		if held || x.State == "lost" {
			x.State, x.Outcome, x.Reason = outcome, outcome, reason
		}
	}
	return x.run, ""
}

func (s *stub) stream(w http.ResponseWriter, r *http.Request) {
	c := make(chan string, 8)
	s.mu.Lock()
	s.next++
	id := s.next
	s.opened++
	s.streams[id] = c
	s.mu.Unlock()
	defer s.set(func() { delete(s.streams, id) })
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	rc := http.NewResponseController(w)
	send := func(e string) {
		data := "{}"
		if e == "hello" && s.protocol > 0 {
			data = fmt.Sprintf(`{"protocol": %d, "news": true}`, s.protocol)
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e, data)
		rc.Flush()
	}
	send("hello")
	send("wake")
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-c:
			if e == "cut" { // обрыв посреди события
				fmt.Fprint(w, "event: wa")
				rc.Flush()
				panic(http.ErrAbortHandler)
			}
			send(e)
			if e == "bye" {
				return
			}
		}
	}
}
