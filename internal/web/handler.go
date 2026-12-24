package web

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/menkar-dev/doska/internal/mcp"
	"github.com/menkar-dev/doska/internal/service"

	"github.com/menkar-dev/doska/internal/store"
)

type app struct {
	store   *store.Store
	svc     *service.Service
	pages   map[string]*pages
	backups *store.Backups // nil — резервных копий нет (тесты без файла базы)
	limiter *Limiter
	// sharedMode — режим общего токена для страницы пользователей; пусто — токена у сервиса нет.
	sharedMode SharedTokenMode
	// plainExternal — доска названа внешним именем, а HTTPS_ONLY не включён.
	plainExternal bool
	pingEvery     time.Duration // 0 — runnerPingEvery
}

func NewHandler(st *store.Store, svc *service.Service, bk *store.Backups, cfg Config) (http.Handler, error) {
	p, err := loadPages(st)
	if err != nil {
		return nil, fmt.Errorf("шаблоны: %w", err)
	}
	a := &app{store: st, svc: svc, pages: p, backups: bk, limiter: cfg.Limiter, pingEvery: cfg.runnerPing,
		plainExternal: !cfg.HTTPSOnly && ExternalHosts(cfg.AllowedHosts)}
	if cfg.Token != "" {
		a.sharedMode = cfg.sharedMode()
	}
	if bk != nil && st.Snapshot == nil {
		// Переезд карточек при смене процесса и удаление проекта с задачами —
		// только после свежей резервной копии.
		st.Snapshot = bk.Snapshot
	}
	cfg.auth, cfg.users, cfg.tokens, cfg.agents = svc.Auth(), svc.Users(), svc.Tokens(), svc.Agents()
	cfg.forwardedNoted = new(atomic.Int64)
	if err := checkProviders(cfg.Providers); err != nil {
		return nil, err
	}
	if l := cfg.Limiter; l != nil && cfg.loginLimiter == nil {
		cfg.loginLimiter = NewLimiter(int(l.burst)*loginBurstFactor, l.refill)
	}
	if cfg.open, err = openSet(cfg.Providers); err != nil {
		return nil, err
	}
	mux := &recMux{ServeMux: http.NewServeMux()}
	rt := &router{recMux: mux}
	a.routesAPI(rt)
	a.routesUsers(rt)
	a.routesAgents(rt)
	a.routesPermissions(rt)
	a.routesRuns(rt)
	a.routesUI(mux)
	cfg.routesLogin(mux)
	routesLang(mux, cfg.secure)
	// Тело /mcp — с потолком: attach_file несёт файл в base64 (×4/3) плюс конверт.
	mcpMax := int64(10<<20)*4/3 + 1<<20
	if max, ok := svc.Attachments().Limits(); ok {
		mcpMax = max*4/3 + 1<<20
	}
	mcpH := http.MaxBytesHandler(cfg.mcpGuard(mcp.McpHandler(st, svc)), mcpMax)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		// attach_file несёт файл в теле: срок чтения — как у загрузки по REST,
		// а не общие 30 с сервера, рассчитанные на JSON.
		if r.Method == http.MethodPost {
			rc := http.NewResponseController(w)
			rc.SetReadDeadline(time.Now().Add(uploadTimeout))
			rc.SetWriteDeadline(time.Now().Add(uploadTimeout + time.Minute))
		}
		mcpH.ServeHTTP(w, r)
	})
	// Проба связи из интерфейса: отвечает только вошедшему.
	mux.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	// /healthz доступен по секрету проверки (healthOnly) и говорит только «ok» или «degraded» (последняя
	// резервная копия не удалась; код ответа от этого не зависит — перезапуск
	// контейнера копию не починит). Подробности — в /api/summary, за токеном.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := st.Ping(r.Context()); err != nil {
			log.Printf("healthz: база: %v", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if s := bk.Status(); s != nil && !s.OK {
			w.Write([]byte("degraded\n"))
			return
		}
		w.Write([]byte("ok\n"))
	})
	var h http.Handler = cfg.withActor(a.browserErrors(mux))
	h = cfg.ownerGuard(h)
	h = ownerAuthor(h)
	h = oneAuthor(h)
	h = userAuthor(h)
	h = reqLang(h)
	h = requireJSON(h)
	// Вход — раньше разбора тела: без учётных данных ответ одинаков для любого адреса.
	h = cfg.requireAuth(h)
	runners := a.runnerRoutes()
	h = a.runnerGate(cfg, runners, h)
	h = cfg.healthOnly(h, mux)
	h = crossOrigin(h)
	h = hostGuard(cfg.AllowedHosts, h)
	h = cfg.securityHeaders(h)
	return routed{h, rt.table, append(mux.patterns, runners.patterns...)}, nil
}

// HealthURL — куда стучится -health: LISTEN_ADDR без хоста или с 0.0.0.0/::
// слушает и loopback, с конкретным хостом — только его.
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

// HealthRequest — запрос /healthz локального сервиса: с секретом и с Host из ALLOWED_HOSTS.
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
