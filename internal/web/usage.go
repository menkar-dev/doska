package web

import (
	"log"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
)

var screenNames = map[string]string{
	"GET /{$}": "screen.board", "GET /backlog": "screen.backlog", "GET /browse/{key}": "screen.issue",
	"GET /search": "screen.search", "GET /sprints": "screen.sprints", "GET /sprints/plan": "screen.plan",
	"GET /sprints/{id}": "screen.sprint", "GET /releases": "screen.releases", "GET /reports": "screen.reports",
	"GET /dashboard": "screen.dashboard", "GET /status": "screen.status", "GET /inbox": "screen.inbox",
	"GET /activity": "screen.activity", "GET /roadmap": "screen.roadmap", "GET /account": "screen.account",
	"GET /settings/projects/{key}": "screen.settings", "GET /settings/workspace": "screen.settings",
	"GET /settings/import": "screen.settings", "GET /settings/users": "screen.settings",
	"GET /settings/permissions": "screen.settings",
}

// fullLoad: a person opens a page in a browser. A script's fetch, the automatic refresh among them,
// does not ask for text/html; Sec-Fetch-Dest is sent only over https and localhost.
func fullLoad(r *http.Request) bool {
	via := authOf(r)
	dest := r.Header.Get("Sec-Fetch-Dest")
	return r.Method == http.MethodGet && (via == viaCookie || via == viaOpen) &&
		strings.Contains(r.Header.Get("Accept"), "text/html") && (dest == "" || dest == "document") &&
		r.Header.Get("Sec-Purpose") == ""
}

func (a *app) count(name string, audience issue.UsageAudience) {
	if err := a.svc.Usage().Count(name, audience, 1); err != nil {
		log.Printf("usage statistics: %q: %v", name, err)
	}
}

func (a *app) countEmptySearch(r *http.Request) {
	if fullLoad(r) {
		a.count(issue.UsageSearchEmpty, issue.UsagePeople)
	}
}

// countUsage counts what the server sees. Agents are the callers that come with a token.
func (a *app) countUsage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agent := authOf(r) == viaBearer
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if !a.svc.Usage().Enabled() || !(fullLoad(r) || agent && (api || r.URL.Path == "/mcp")) {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		// 400 is a page whose query did not parse
		if sw.code >= 300 && sw.code != http.StatusBadRequest {
			return
		}
		q := r.URL.Query()
		asked := q.Get("jql") != "" || q.Get("bq") != ""
		switch {
		case agent && r.URL.Path == "/mcp":
			if r.Method == http.MethodPost {
				a.count(issue.UsageMCPCall, issue.UsageAgents)
			}
		case agent:
			name := issue.UsageAPIWrite
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				name = issue.UsageAPIRead
			}
			a.count(name, issue.UsageAgents)
			if asked && sw.code < 300 {
				a.count(issue.UsageAPIJQL, issue.UsageAgents)
			}
		default:
			// the mux has filled in the pattern by now
			if name := screenNames[r.Pattern]; name != "" {
				a.count(name, issue.UsagePeople)
				if asked && (name == "screen.board" || name == "screen.backlog" || name == "screen.search") {
					a.count(issue.UsageJQL, issue.UsagePeople)
				}
			}
		}
	})
}

func (a *app) routesUsage(mux *router) {
	mux.api("POST /usage/counts", a.apiUsageCounts)
	mux.api("PUT /usage/settings", a.apiUsageSettings)
	mux.api("DELETE /usage", a.apiUsageDelete)
}

// internal: the batch of the board's own scripts
func (a *app) apiUsageCounts(w http.ResponseWriter, r *http.Request) {
	if authOf(r) == viaBearer {
		writeKey(w, r, http.StatusForbidden, "err.usage.browser_only")
		return
	}
	var in struct {
		Counts map[string]int `json:"counts"`
	}
	err := readJSON(r, &in)
	if err == nil {
		err = a.svc.Usage().CountBrowser(in.Counts)
	}
	reply(w, r, http.StatusOK, okReply, err)
}

func (a *app) apiUsageSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	reply(w, r, http.StatusOK, okReply, a.svc.Usage().SetEnabled(r.Context(), in.Enabled))
}

func (a *app) apiUsageDelete(w http.ResponseWriter, r *http.Request) {
	err := cookieAdmin(r)
	if err == nil {
		err = a.svc.Usage().DeleteAll(r.Context())
	}
	reply(w, r, http.StatusOK, okReply, err)
}

func (a *app) pageUsage(w http.ResponseWriter, r *http.Request) {
	report, err := a.svc.Usage().Report(r.Context())
	if err != nil {
		uiErr(w, r, err)
		return
	}
	a.render(w, r, a.pg(r).usage, struct {
		common
		Report service.UsageReportDTO
	}{a.common(r, "settings", "usage.title"), report})
}
