package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

const (
	issuePath   = "/api/v1/agent-tokens"
	issueHeader = "X-Issue-Secret"
	issueBurst  = 10
	issueRefill = 30 * time.Second
)

type sessionKey struct{}

func sessionOf(r *http.Request) *service.AgentSession {
	s, _ := r.Context().Value(sessionKey{}).(*service.AgentSession)
	return s
}

func (a *app) routesAgentTokens(mux *router) {
	mux.api("GET /agent-tokens/self", a.apiAgentTokenSelf)
	mux.api("DELETE /agent-tokens/self", a.apiAgentTokenRevoke)
}

func (a *app) apiAgentTokenSelf(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(r)
	if s == nil {
		writeErr(w, r, i18n.Forbidden("err.agents.session_only"))
		return
	}
	writeJSON(w, http.StatusOK, s.Self())
}

func (a *app) apiAgentTokenRevoke(w http.ResponseWriter, r *http.Request) {
	reply(w, r, http.StatusOK, okReply, a.svc.Agents().RevokeOwnSession(r.Context()))
}

// The one route that takes the issuing secret; a Bearer token means nothing here. It stands before
// requireAuth and has its own limiter, so a stranger's bad tokens do not spend it.
func (a *app) issueRoutes(c Config) *recMux {
	mux := &recMux{ServeMux: http.NewServeMux()}
	// the content type is looked at only after the secret: a stranger learns nothing past 401
	body := requireJSON(http.MaxBytesHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in service.AgentTokenInputDTO
		if err := readJSON(r, &in); err != nil {
			writeErr(w, r, err)
			return
		}
		out, err := a.svc.Agents().IssueSession(r.Context(), service.SecretGen(c.IssueSecret), in, c.tokenTTL())
		reply(w, r, http.StatusCreated, out, err)
	}), 4<<10))
	mux.HandleFunc("POST "+issuePath, func(w http.ResponseWriter, r *http.Request) {
		ip := limitKey(c.clientIP(r))
		free := c.issueLimiter.Acquire(ip)
		if !free {
			// a queue, not a lockout: the right secret still gets in, one attempt per address at a time
			done, ok := c.issueLimiter.Slow(r.Context(), ip, c.issueLimiter.slow)
			if !ok {
				tooMany(w, r)
				return
			}
			defer done()
		}
		if c.IssueSecret == "" || !equalSecret(r.Header.Get(issueHeader), c.IssueSecret) {
			log.Printf("agent token refused: wrong or missing issuing secret, %s", c.clientIP(r))
			if !free {
				tooMany(w, r)
				return
			}
			writeKey(w, r, http.StatusUnauthorized, "err.auth.issue_secret")
			return
		}
		if free {
			c.issueLimiter.Refund(ip)
		}
		body.ServeHTTP(w, r)
	})
	return mux
}

// only the exact path: any other spelling falls through to requireAuth
func issueGate(mux http.Handler, next http.Handler) http.Handler {
	inner := reqLang(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != issuePath {
			next.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

// A session token signs with any name it holds: the one named by the request decides whose rights apply.
// userAuthor, further in, still refuses every other name.
func (c Config) sessionName(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := sessionOf(r)
		if s == nil || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		q := r.URL.Query()
		name := strings.TrimSpace(q.Get("author"))
		if name == "" && write {
			name = bodyAuthor(r)
		} else if name == "" {
			name = strings.TrimSpace(q.Get("who"))
		}
		if name == "" || name == s.Primary.Author {
			next.ServeHTTP(w, r)
			return
		}
		u := s.Named(name)
		if u == nil {
			if write {
				writeKey(w, r, http.StatusForbidden, "err.auth.session_name", name)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		p, err := c.auth.PrincipalFor(r.Context(), u)
		if err != nil {
			logAccessFailure(r, u.Username, err)
			writeKey(w, r, http.StatusInternalServerError, "err.auth.internal")
			return
		}
		ctx := context.WithValue(r.Context(), tokenUserKey{}, u)
		next.ServeHTTP(w, r.WithContext(service.WithWriter(ctx, p)))
	})
}

// the author of a JSON body; the body stays readable
func bodyAuthor(r *http.Request) string {
	if r.Body == nil || !isJSON(r) || isUpload(r) {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(b), r.Body))
	if err != nil {
		return ""
	}
	var m struct {
		Author string `json:"author"`
	}
	json.Unmarshal(b, &m)
	return strings.TrimSpace(m.Author)
}
