package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
)

// Адреса программы запуска (docs/agent-launch.md). У них свой маршрутизатор и свой токен: этот токен не доходит до
// остальных обработчиков, а остальные токены и cookie — до этих.

const (
	runnerPrefix = "/api/v1/runner/"
	// runnerPingEvery — как часто поток подаёт признак жизни и перепроверяет токен.
	runnerPingEvery = 15 * time.Second
	runnerWriteWait = 10 * time.Second
	// runnerProtocol растёт, когда прежняя программа новую доску не поймёт.
	runnerProtocol = 1
	// Запросов подряд от одной программы и пауза, за которую прибавляется ещё один: с запасом на двадцать запусков.
	runnerBurst  = 120
	runnerRefill = 100 * time.Millisecond
)

type runnerKey struct{}

func runnerOf(r *http.Request) *service.Runner {
	x, _ := r.Context().Value(runnerKey{}).(*service.Runner)
	return x
}

func bearerOf(r *http.Request) string {
	v, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(v)
}

func (a *app) runnerRoutes() *recMux {
	mux := &recMux{ServeMux: http.NewServeMux()}
	on := func(method, path string, h http.HandlerFunc) { mux.HandleFunc(method+" "+runnerPrefix+path, h) }
	on("GET", "stream", a.runnerStream)
	on("GET", "runs", a.runnerRuns)
	on("POST", "runs/{id}/claim", a.runnerClaim)
	on("POST", "runs/{id}/heartbeat", a.runnerBeat)
	on("POST", "runs/{id}/finish", a.runnerFinish)
	on("POST", "runs/{id}/defer", a.runnerDefer)
	return mux
}

// runnerGate уводит адреса программы запуска к своему маршрутизатору, прочее отдаёт next.
func (a *app) runnerGate(c Config, mux http.Handler, next http.Handler) http.Handler {
	inner := reqLang(requireJSON(mux))
	pace := NewLimiter(runnerBurst, runnerRefill)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(path.Clean(r.URL.Path)+"/", runnerPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		var x *service.Runner
		raw, err := bearerOf(r), service.ErrRunnerToken
		if c.Token != "" && raw != "" {
			x, err = a.svc.Runs().RunnerByToken(r.Context(), raw)
		}
		if err != nil && !errors.Is(err, service.ErrRunnerToken) {
			log.Printf("программа запуска: токен не проверен: %v", err)
			w.Header().Set("Retry-After", "5")
			writeKey(w, r, http.StatusServiceUnavailable, "err.runs.unavailable")
			return
		}
		if err != nil {
			if raw != "" && c.Limiter != nil && !c.Limiter.Acquire(limitKey(c.clientIP(r))) {
				tooMany(w, r)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="doska"`)
			writeKey(w, r, http.StatusUnauthorized, "err.runs.token")
			return
		}
		if !pace.Acquire(strconv.FormatInt(x.ID(), 10)) {
			w.Header().Set("Retry-After", "1")
			writeKey(w, r, http.StatusTooManyRequests, "err.runs.too_many")
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), runnerKey{}, x)))
	})
}

func (a *app) runnerPing() time.Duration {
	if a.pingEvery > 0 {
		return a.pingEvery
	}
	return runnerPingEvery
}

func runnerTerms() map[string]any {
	return map[string]any{"lease_seconds": int(issue.RunLease.Seconds()), "heartbeat_seconds": int(issue.RunHeartbeat.Seconds())}
}

// GET /api/v1/runner/stream — сигналы программе. Сам запуск поток не несёт.
func (a *app) runnerStream(w http.ResponseWriter, r *http.Request) {
	s := a.svc.Runs().Subscribe(runnerOf(r))
	defer s.Close()
	rc := http.NewResponseController(w)
	// Срок чтения сервера оборвал бы и поток: по нему закрывается контекст запроса.
	rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	send := func(event string, data any) bool {
		b, err := json.Marshal(data)
		if err != nil {
			return false
		}
		rc.SetWriteDeadline(time.Now().Add(runnerWriteWait))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	none := struct{}{}
	hello := runnerTerms()
	hello["ping_seconds"] = int(a.runnerPing().Seconds())
	hello["protocol"] = runnerProtocol
	if !send("hello", hello) || !send("wake", none) {
		return
	}
	t := time.NewTicker(a.runnerPing())
	defer t.Stop()
	for {
		event := "ping"
		select {
		case <-r.Context().Done():
			return
		case <-s.Done:
			send("bye", none)
			return
		case <-s.Wake:
			event = "wake"
		case <-t.C:
		}
		if !a.svc.Runs().RunnerValid(r.Context(), runnerOf(r)) {
			send("bye", none)
			return
		}
		if !send(event, none) {
			return
		}
	}
}

func (a *app) runnerRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := a.svc.Runs().RunnerRuns(r.Context(), runnerOf(r))
	out := runnerTerms()
	out["runs"] = runs
	reply(w, r, http.StatusOK, out, err)
}

// runnerBody — номер запуска и тело запроса программы; false — ответ уже отдан.
func runnerBody(w http.ResponseWriter, r *http.Request, in any) (int64, bool) {
	id, err := pathInt(r, "id")
	if err == nil {
		err = readJSON(r, in)
	}
	if err != nil {
		writeErr(w, r, err)
		return 0, false
	}
	return id, true
}

func (a *app) runnerClaim(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Claim string `json:"claim"`
	}
	if id, ok := runnerBody(w, r, &in); ok {
		x, err := a.svc.Runs().Claim(r.Context(), runnerOf(r), id, in.Claim)
		reply(w, r, http.StatusOK, x, err)
	}
}

func (a *app) runnerBeat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Claim   string `json:"claim"`
		Running bool   `json:"running"`
	}
	if id, ok := runnerBody(w, r, &in); ok {
		x, err := a.svc.Runs().Beat(r.Context(), runnerOf(r), id, in.Claim, in.Running)
		reply(w, r, http.StatusOK, x, err)
	}
}

func (a *app) runnerFinish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Claim   string `json:"claim"`
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	if id, ok := runnerBody(w, r, &in); ok {
		x, err := a.svc.Runs().Finish(r.Context(), runnerOf(r), id, in.Claim, in.Outcome, in.Reason)
		reply(w, r, http.StatusOK, x, err)
	}
}

func (a *app) runnerDefer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if id, ok := runnerBody(w, r, &in); ok {
		reply(w, r, http.StatusOK, okReply, a.svc.Runs().Defer(r.Context(), runnerOf(r), id, in.Reason))
	}
}
