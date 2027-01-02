package web

import (
	"crypto/rand"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/menkar-dev/doska/internal/mcp"
	"github.com/menkar-dev/doska/internal/service"

	"github.com/menkar-dev/doska/internal/store"
)

type app struct {
	store   *store.Store
	svc     *service.Service
	pages   map[string]func() *pages
	limiter *Limiter
	bench   *Limiter // paces checks and tests of the extension editor
	// empty: the service has no token
	sharedMode SharedTokenMode
	// an external host name without HTTPS_ONLY
	plainExternal bool
	pingEvery     time.Duration
	// empty means no launch tokens, there is no issuing secret
	issueGen string
	backup   *backupWatch // nil: not checked
	second   *backupWatch // the second place of copies, nil if none
}

func NewHandler(st *store.Store, svc *service.Service, cfg Config) (http.Handler, error) {
	p, err := loadPages(st)
	if err != nil {
		return nil, fmt.Errorf("шаблоны: %w", err)
	}
	a := &app{store: st, svc: svc, pages: p, limiter: cfg.Limiter, bench: NewLimiter(30, 500*time.Millisecond), pingEvery: cfg.runnerPing, issueGen: service.SecretGen(cfg.IssueSecret),
		plainExternal: !cfg.HTTPSOnly && ExternalHosts(cfg.AllowedHosts), backup: newBackupWatch(cfg.BackupStateFile, cfg.now),
		second: newBackupWatch(cfg.SecondStateFile, cfg.now)}
	if cfg.Token != "" {
		a.sharedMode = cfg.sharedMode()
	}
	cfg.auth, cfg.users, cfg.tokens, cfg.agents = svc.Auth(), svc.Users(), svc.Tokens(), svc.Agents()
	cfg.second = svc.SecondStep()
	cfg.forwardedNoted = new(atomic.Int64)
	if len(cfg.SessionKey) == 0 {
		cfg.SessionKey = make([]byte, 32)
		rand.Read(cfg.SessionKey)
	}
	if cfg.issueLimiter == nil {
		cfg.issueLimiter = NewLimiter(issueBurst, issueRefill)
	}
	if err := checkProviders(cfg.Providers); err != nil {
		return nil, err
	}
	if l := cfg.Limiter; l != nil && cfg.loginLimiter == nil {
		cfg.loginLimiter = NewLimiter(int(l.burst)*loginBurstFactor, l.refill)
	}
	if l := cfg.Limiter; l != nil && cfg.knownLimiter == nil {
		cfg.knownLimiter = NewLimiter(int(l.burst), l.refill)
		cfg.knownLimiter.now = l.now
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.open, err = openSet(cfg.Providers); err != nil {
		return nil, err
	}
	mux := &recMux{ServeMux: http.NewServeMux()}
	rt := &router{recMux: mux}
	a.routesAPI(rt)
	a.routesUsers(rt)
	a.routesAgents(rt)
	a.routesAgentTokens(rt)
	a.routesPermissions(rt)
	a.routesRuns(rt)
	a.routesGit(rt, cfg)
	a.routesUsage(rt)
	a.routesUI(mux)
	cfg.routesLogin(mux)
	cfg.routesCode(mux)
	a.routesSecondStep(mux, cfg)
	cfg.routesLang(mux)
	// attach_file sends the file in base64 (×4/3) plus the envelope.
	mcpMax := int64(10<<20)*4/3 + 1<<20
	if max, ok := svc.Attachments().Limits(); ok {
		mcpMax = max*4/3 + 1<<20
	}
	mcpH := http.MaxBytesHandler(cfg.mcpGuard(mcp.McpHandler(st, svc)), mcpMax)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		// the server's 30 s is meant for JSON
		if r.Method == http.MethodPost {
			rc := http.NewResponseController(w)
			rc.SetReadDeadline(time.Now().Add(uploadTimeout))
			rc.SetWriteDeadline(time.Now().Add(uploadTimeout + time.Minute))
		}
		mcpH.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	// Replies only "ok", details go to the log.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := st.Ping(r.Context()); err != nil {
			log.Printf("healthz: база: %v", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
		// Status stays 200: a late copy is no reason to restart the board.
		if _, late := a.backup.state(); late {
			w.Write([]byte("backup: late\n"))
		}
		if _, late := a.second.state(); late {
			w.Write([]byte("second backup: late\n"))
		}
	})
	var h http.Handler = cfg.withActor(a.countUsage(a.browserErrors(mux)))
	h = cfg.ownerGuard(h)
	h = ownerAuthor(h)
	h = oneAuthor(h)
	h = userAuthor(h)
	h = cfg.sessionName(h)
	h = reqLang(h)
	h = requireJSON(h)
	// Before the body is parsed: without login every address answers the same.
	h = cfg.requireAuth(h)
	runners := a.runnerRoutes()
	h = a.runnerGate(cfg, runners, h)
	issuing := a.issueRoutes(cfg)
	h = issueGate(issuing, h)
	reports := a.gitReportRoutes(cfg)
	h = gitGate(reports, h)
	h = cfg.healthOnly(h, mux)
	h = crossOrigin(h)
	h = hostGuard(cfg.AllowedHosts, h)
	h = cfg.securityHeaders(h)
	return routed{h, rt.table, slices.Concat(mux.patterns, runners.patterns, issuing.patterns, reports.patterns)}, nil
}

// An empty host, 0.0.0.0 or :: in LISTEN_ADDR covers loopback, a specific host only itself.
func HealthURL(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("LISTEN_ADDR=%q: %w", listen, err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

// with the secret and a Host from ALLOWED_HOSTS
func HealthRequest(listen string, hosts []string, secret string) (*http.Request, error) {
	u, err := HealthURL(listen)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for _, h := range hosts {
		if h != "*" {
			req.Host = h
			break
		}
	}
	req.Header.Set(healthHeader, secret)
	return req, nil
}
