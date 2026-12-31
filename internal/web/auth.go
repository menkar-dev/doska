package web

// Слои снаружи внутрь собраны в newHandler. Без входа отвечают только openRoutes; /healthz и выдача токенов агентов — по своим секретам.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/mcp"
	"github.com/menkar-dev/doska/internal/service"
)

type Config struct {
	// The shared token; empty — there is none.
	Token string
	// Empty — session tokens of agents are neither issued nor accepted.
	IssueSecret string
	// How long a session token lives without use; 0 — an hour.
	AgentTokenTTL time.Duration
	// Signs the login cookie; empty — random, so logins die with the process.
	SessionKey []byte
	// tests only: no authentication at all
	noAuth       bool
	issueLimiter *Limiter
	// пусто — on
	SharedMode SharedTokenMode
	// "host:port" — точно, "host" — с любым портом, "*" — без проверки
	AllowedHosts []string
	auth         *service.AuthService
	users        *service.UserService
	tokens       *service.TokenService
	agents       *service.AgentService
	second       *service.SecondStepService
	// Limiter — неудачные попытки входа и неверные Bearer; nil — без лимита.
	Limiter *Limiter
	// от них принимается X-Forwarded-For
	TrustedProxies []netip.Prefix
	// без прокси X-Forwarded-Proto подделывает кто угодно
	TrustForwardedProto bool
	HTTPSOnly           bool
	// по умолчанию owner — только интерфейс
	OwnerBearer bool
	// неудачные входы на логин со всех адресов
	loginLimiter *Limiter
	// попытки с меткой знакомого браузера, по метке
	knownLimiter *Limiter
	// часы метки; nil — time.Now
	now        func() time.Time
	runnerPing time.Duration
	// опрашиваются после встроенных
	Providers []IdentityProvider
	// пустой — /healthz отвечает 404 всем
	HealthSecret string
	// the time of the last dump, written by pgbackup; empty: not checked
	BackupStateFile string
	// the same for the second place of the copies; empty: there is none
	SecondStateFile string
	// «МЕТОД путь»
	open map[string]bool
	// the board's address as the hook script reaches it; empty — the address the script was downloaded from
	PublicURL string
	// когда в лог писали о чужом X-Forwarded-For
	forwardedNoted *atomic.Int64
}

const authCookie = "taskboard_auth"

// во сколько раз ведро логина шире ведра адреса
const loginBurstFactor = 4

func ParseHosts(v string) []string {
	var out []string
	for _, h := range strings.Split(v, ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			out = append(out, h)
		}
	}
	return out
}

func splitHost(v string) (host, port string) {
	v = strings.ToLower(strings.TrimSpace(v))
	if h, p, err := net.SplitHostPort(v); err == nil {
		return h, p
	}
	return strings.TrimSuffix(strings.TrimPrefix(v, "["), "]"), ""
}

func hostAllowed(allowed []string, host string) bool {
	h, p := splitHost(host)
	for _, a := range allowed {
		if a == "*" {
			return true
		}
		ah, ap := splitHost(a)
		if ah == h && (ap == "" || ap == p) {
			return true
		}
	}
	return false
}

func hostGuard(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostAllowed(allowed, r.Host) {
			// не JSON намеренно: сюда приходят браузеры с чужим именем
			if browserPath(r.URL.Path) {
				barePage(w, r, http.StatusForbidden, i18n.Tr(langOf(r), "errpage.host", r.Host))
				return
			}
			http.Error(w, "403: Host "+r.Host+" is not in ALLOWED_HOSTS", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// inline-стили — ради style="width:…" полосок прогресса и цветов меток
const cspPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func (c Config) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; p == "/api" || p == "/mcp" || strings.HasPrefix(p, "/api/") {
			w = noStore{w}
			w.Header().Set("Cache-Control", "no-store")
		}
		h := w.Header()
		c.noteForwarded(r)
		if c.HTTPSOnly && c.secure(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.Set("Content-Security-Policy", cspPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func crossOrigin(next http.Handler) http.Handler {
	p := http.NewCrossOriginProtection()
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeKey(w, r, http.StatusForbidden, "err.auth.csrf")
	}))
	return p.Handler(next)
}

// Cookie «v2.<сессия>.<выдана>.<истекает>.<подпись>», HMAC ключом Config.SessionKey. Выход удаляет строку сессии, и унесённая cookie мертва.
const cookieVersion = "v2"

func signSession(key []byte, payload string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

func sessionCookie(key []byte, id string, issued, expires time.Time) string {
	payload := fmt.Sprintf("%s.%s.%d.%d", cookieVersion, id, issued.Unix(), expires.Unix())
	return payload + "." + signSession(key, payload)
}

func parseSession(key []byte, v string, now time.Time) (string, bool) {
	i := strings.LastIndexByte(v, '.')
	if i < 0 {
		return "", false
	}
	payload, sig := v[:i], v[i+1:]
	if !equalSecret(sig, signSession(key, payload)) {
		return "", false
	}
	parts := strings.Split(payload, ".")
	if len(parts) != 4 || parts[0] != cookieVersion {
		return "", false
	}
	issued, err1 := strconv.ParseInt(parts[2], 10, 64)
	exp, err2 := strconv.ParseInt(parts[3], 10, 64)
	if err1 != nil || err2 != nil || issued > now.Unix()+60 || exp <= now.Unix() || exp-issued > int64(service.SessionTTL/time.Second) {
		return "", false
	}
	return parts[1], true
}

// за постоянное время и не выдаёт длину: сравниваются хэши
func equalSecret(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1 && got != ""
}

type authVia int

const (
	viaNone authVia = iota
	viaBearer
	viaCookie
	viaOpen
)

type viaKey struct{}

type tokenUserKey struct{}

func authOf(r *http.Request) authVia {
	v, _ := r.Context().Value(viaKey{}).(authVia)
	return v
}

// nil — общий токен, cookie или без токена
func tokenUserOf(r *http.Request) *service.UserDTO {
	u, _ := r.Context().Value(tokenUserKey{}).(*service.UserDTO)
	return u
}

func sharedBearer(r *http.Request) bool { return authOf(r) == viaBearer && tokenUserOf(r) == nil }

// bearerBad — неудачная попытка. cookie — только для страниц и /api; personal — личный токен;
// ses — токен сессии агентов (тогда тоже personal, u — его основное имя).
func (c Config) authorize(r *http.Request) (via authVia, u *service.UserDTO, ses *service.AgentSession, personal, bearerBad bool) {
	if c.noAuth {
		return viaOpen, nil, nil, false, false
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		v = strings.TrimSpace(v)
		if equalSecret(v, c.Token) && c.sharedMode() != SharedOff {
			return viaBearer, nil, nil, false, false
		}
		if strings.HasPrefix(v, service.AgentTokenScheme) && c.IssueSecret != "" && c.agents != nil {
			if s, ok := c.agents.AuthenticateSession(r.Context(), v, service.SecretGen(c.IssueSecret), c.tokenTTL()); ok {
				return viaBearer, s.Primary, s, true, false
			}
		}
		if c.tokens != nil && service.LooksLikePersonalToken(v) {
			if u, ok := c.tokens.Authenticate(r.Context(), v); ok {
				return viaBearer, u, nil, true, false
			}
		}
		return viaNone, nil, nil, false, true
	}
	if r.URL.Path == "/mcp" {
		return viaNone, nil, nil, false, false
	}
	if id, ok := c.sessionID(r); ok {
		if u, ok := c.auth.SessionUser(r.Context(), id, time.Now()); ok {
			return viaCookie, u, nil, false, false
		}
	}
	return viaNone, nil, nil, false, false
}

func (c Config) tokenTTL() time.Duration {
	if c.AgentTokenTTL > 0 {
		return c.AgentTokenTTL
	}
	return time.Hour
}

func (c Config) sessionID(r *http.Request) (string, bool) {
	name, allowed := c.sessionCookieName(r)
	ck, err := r.Cookie(name)
	if err != nil || !allowed {
		return "", false
	}
	return parseSession(c.SessionKey, ck.Value, time.Now())
}

// только точные пары «МЕТОД путь», остальное закрыто по умолчанию
var openRoutes = []string{"GET /login", "POST /login", "GET " + codePath, "POST " + codePath, "GET /static/style.css"}

const healthHeader = "X-Health-Secret"

// путь сравнивается буквально: «..», «//» и %-кодирование в список не попадают
func (c Config) isOpen(r *http.Request) bool { return c.open[r.Method+" "+r.URL.EscapedPath()] }

// иначе 404 — и вошедшим тоже
func (c Config) healthOnly(next http.Handler, health http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || c.HealthSecret == "" ||
			!equalSecret(r.Header.Get(healthHeader), c.HealthSecret) {
			http.NotFound(w, r)
			return
		}
		health.ServeHTTP(w, r)
	})
}

func (c Config) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		via, u, ses, personal, bad := c.authorize(r)
		// Жетон тратит только неверный токен. Отключённый общий токен — не подбор: иначе вместо подсказки агент увидел бы 429.
		refused := bad && c.sharedRefused(r)
		if bad && !refused && c.Limiter != nil && !c.Limiter.Acquire(limitKey(c.clientIP(r))) {
			tooMany(w, r)
			return
		}
		// a session token works on the API and MCP only: no pages, no settings
		if ses != nil && !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/mcp" {
			writeKey(w, r, http.StatusForbidden, "err.auth.session_pages")
			return
		}
		if ses != nil && ses.Launch && r.URL.Path != "/mcp" {
			writeKey(w, r, http.StatusForbidden, "err.auth.launch_token")
			return
		}
		if via == viaCookie && u != nil && !mayWhileEnrolling(r) && c.holdForSecondStep(w, r, u) {
			return
		}
		if via != viaNone || c.isOpen(r) {
			ctx := context.WithValue(r.Context(), viaKey{}, via)
			if personal {
				ctx = context.WithValue(ctx, tokenUserKey{}, u)
			}
			if ses != nil {
				ctx = context.WithValue(ctx, sessionKey{}, ses)
				ctx = service.WithAgentSession(ctx, ses.ID)
			}
			if via == viaCookie {
				id, _ := c.sessionID(r)
				ctx = service.WithBrowserSession(ctx, id)
			}
			if u != nil {
				p, err := c.auth.PrincipalFor(ctx, u)
				if err != nil {
					logAccessFailure(r, u.Username, err)
					writeKey(w, r, http.StatusInternalServerError, "err.auth.internal")
					return
				}
				if ses != nil && ses.Launch {
					p = p.OnlyProject(ses.Project)
				}
				if personal && u.Kind == service.KindAgent {
					ctx = service.WithWriter(ctx, p)
				} else {
					ctx = service.WithPrincipal(ctx, p)
				}
			}
			if via == viaBearer && !personal && c.sharedMode() == SharedWarn && !c.isOpen(r) {
				use := &sharedUse{}
				ctx = context.WithValue(ctx, sharedUseKey{}, use)
				defer func() {
					c.countLegacy(service.LegacyAll)
					c.logShared(true, r, use)
				}()
			}
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="doska"`)
			if refused {
				c.logShared(false, r, &sharedUse{})
				writeKey(w, r, http.StatusUnauthorized, "err.auth.shared_off")
				return
			}
			if r.URL.Path == "/mcp" {
				writeKey(w, r, http.StatusUnauthorized, "err.auth.need_token_mcp")
			} else {
				writeKey(w, r, http.StatusUnauthorized, "err.auth.need_token")
			}
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

// an administrator who still has to turn the second step on is kept on its page
func (c Config) holdForSecondStep(w http.ResponseWriter, r *http.Request, u *service.UserDTO) bool {
	if c.second == nil {
		return false
	}
	must, err := c.second.MustEnroll(r.Context(), u)
	switch {
	case err != nil:
		logAccessFailure(r, u.Username, err)
		writeKey(w, r, http.StatusInternalServerError, "err.auth.internal")
	case !must:
		return false
	case browserPath(r.URL.Path):
		http.Redirect(w, r, secondPath, http.StatusSeeOther)
	default:
		writeKey(w, r, http.StatusForbidden, "err.second.required")
	}
	return true
}

func tooMany(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "30")
	writeKey(w, r, http.StatusTooManyRequests, "err.auth.too_many_logins")
}

// owner — тоже
func (c Config) isUserName(ctx context.Context, name string) bool {
	return c.users != nil && c.users.Exists(ctx, name)
}

func (c Config) actor(r *http.Request) service.Actor {
	a := service.Actor{Via: service.ViaUI, Admin: service.IsAdmin(r.Context()), Principal: service.PrincipalOf(r.Context()), OwnerBearer: c.OwnerBearer}
	if a.Principal != nil {
		a.Name = a.Principal.Name
	}
	if u := tokenUserOf(r); u != nil {
		a.Name, a.Personal = u.Author, true
	}
	if s := sessionOf(r); s != nil {
		a.Names = s.Self().Names
	}
	if r.URL.Path == "/mcp" {
		a.Via = service.ViaMCP
	} else if authOf(r) == viaBearer {
		a.Via = service.ViaREST
	}
	return a
}

func (c Config) withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(service.WithActor(r.Context(), c.actor(r))))
	})
}

// Иначе журнал врал бы, кто что решил. Пустой author и есть owner.
func (c Config) ownerGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		author := r.URL.Query().Get("author")
		noteShared(r.Context(), author, "")
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		if u := tokenUserOf(r); u != nil && write {
			sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
			next.ServeHTTP(sw, r)
			if sw.code < 400 {
				c.agents.Touch(r.Context(), u.Author)
			}
			return
		}
		// без токена (loopback) подпись проверяется так же
		open := authOf(r) == viaOpen
		if (!open && !sharedBearer(r)) || !write || claimPath(r.URL.Path) ||
			strings.HasPrefix(canonAPIPath(r.URL.Path), "/api/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		isUser := func(a string) bool { return c.isUserName(r.Context(), a) }
		if !open && service.CheckAuthor(c.actor(r), author, isUser) != service.AuthorOK {
			writeKey(w, r, http.StatusForbidden, "err.auth.signed_as_user")
			return
		}
		signer, err := c.agents.Signer(r.Context(), author)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		if signer != strings.TrimSpace(author) {
			q := r.URL.Query()
			q.Set("author", signer)
			r.URL.RawQuery = q.Encode()
		}
		// только после удавшейся записи
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		if sw.code < 400 {
			if !open {
				c.countLegacy(author)
			}
			c.agents.Touch(r.Context(), signer)
		}
	})
}

// читает тело целиком (потолок — MaxBytesHandler снаружи) и отдаёт дальше
func (c Config) mcpGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(mcp.SignedAsHeader)
		r.Header.Del(mcp.PersonalHeader)
		r.Header.Del(mcp.SharedHeader)
		r.Header.Del(mcp.WriterHeader)
		r.Header.Del(mcp.SessionHeader)
		r.Header.Del(mcp.NamesHeader)
		r.Header.Del(mcp.LaunchHeader)
		ses := sessionOf(r)
		if u := tokenUserOf(r); u != nil {
			// принципал человека до инструментов SDK не доходит, и он увидел бы чужие проекты
			if u.Kind != service.KindAgent {
				writeKey(w, r, http.StatusForbidden, "err.tokens.mcp_agents_only")
				return
			}
			r.Header.Set(mcp.SignedAsHeader, url.QueryEscape(u.Author))
			r.Header.Set(mcp.PersonalHeader, "1")
			r.Header.Set(mcp.WriterHeader, strconv.FormatInt(u.ID, 10))
		}
		if ses != nil {
			names := url.Values{}
			for _, u := range ses.Names {
				names.Set(u.Author, strconv.FormatInt(u.ID, 10))
			}
			r.Header.Set(mcp.SessionHeader, strconv.FormatInt(ses.ID, 10))
			r.Header.Set(mcp.NamesHeader, names.Encode())
			if ses.Launch {
				r.Header.Set(mcp.LaunchHeader, url.QueryEscape(ses.Project))
			}
		}
		personal := tokenUserOf(r)
		if r.Method != http.MethodPost || (!sharedBearer(r) && personal == nil) {
			next.ServeHTTP(w, r)
			return
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			writeErr(w, r, i18n.Invalid("err.body.read", err))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		var calls []struct {
			Params struct {
				Name      string `json:"name"`
				Arguments struct {
					Author string `json:"author"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(b, &calls) != nil {
			var one struct {
				Params struct {
					Name      string `json:"name"`
					Arguments struct {
						Author string `json:"author"`
					} `json:"arguments"`
				} `json:"params"`
			}
			if json.Unmarshal(b, &one) == nil {
				calls = append(calls, one)
			}
		}
		if personal != nil {
			// второй рубеж к заголовку подписи
			for _, call := range calls {
				a := strings.TrimSpace(call.Params.Arguments.Author)
				if !mcp.SignedTool(call.Params.Name) || a == "" || a == personal.Author {
					continue
				}
				if ses == nil {
					writeKey(w, r, http.StatusForbidden, "err.auth.token_author", a, personal.Author)
					return
				}
				if ses.Named(a) == nil {
					writeKey(w, r, http.StatusForbidden, "err.auth.session_name", a)
					return
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		isUser := func(a string) bool { return c.isUserName(r.Context(), a) }
		actor := service.Actor{Via: service.ViaMCP, OwnerBearer: c.OwnerBearer}
		for _, call := range calls {
			noteShared(r.Context(), call.Params.Arguments.Author, call.Params.Name)
			if !c.OwnerBearer && service.CheckAuthor(actor, call.Params.Arguments.Author, isUser) == service.AuthorUser {
				writeKey(w, r, http.StatusForbidden, "err.auth.signed_as_user")
				return
			}
		}
		// учёт — в обёртке инструмента (mcp.addTool)
		r.Header.Set(mcp.SharedHeader, "1")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (c Config) countLegacy(author string) {
	if c.tokens != nil {
		c.tokens.CountLegacy(strings.TrimSpace(author))
	}
}

// ?author= принудительно имя вошедшего; owner остаётся под своей подписью
func userAuthor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/")
		if u := tokenUserOf(r); u != nil && write {
			q := r.URL.Query()
			if a := strings.TrimSpace(q.Get("author")); a != "" && a != u.Author {
				writeKey(w, r, http.StatusForbidden, "err.auth.token_author", a, u.Author)
				return
			}
			q.Set("author", u.Author)
			r.URL.RawQuery = q.Encode()
		} else if p := service.PrincipalOf(r.Context()); p != nil && !p.Owner && authOf(r) == viaCookie && write {
			q := r.URL.Query()
			q.Set("author", p.Name)
			r.URL.RawQuery = q.Encode()
		}
		next.ServeHTTP(w, r)
	})
}

// Интерфейс автора не шлёт. Стоит после oneAuthor. Без токена интерфейс отличается от скрипта по Sec-Fetch-Site, пустой author скрипта остаётся «api».
func ownerAuthor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/")
		p := service.PrincipalOf(r.Context())
		ui := (authOf(r) == viaCookie && p != nil && p.Owner) ||
			(authOf(r) == viaOpen && p == nil && r.Header.Get("Sec-Fetch-Site") == "same-origin")
		if write && ui && strings.TrimSpace(r.URL.Query().Get("author")) == "" {
			q := r.URL.Query()
			q.Set("author", service.UISignature(p))
			r.URL.RawQuery = q.Encode()
		}
		next.ServeHTTP(w, r)
	})
}

// Иначе {"author":"bot"} + ?author=owner обошли бы ownerGuard. Тело загрузки — файл: автор только из ?author=.
func oneAuthor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || !strings.HasPrefix(r.URL.Path, "/api/") ||
			r.Body == nil || !isJSON(r) || isUpload(r) {
			next.ServeHTTP(w, r)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
		if err != nil {
			writeErr(w, r, i18n.Invalid("err.body.read", err))
			return
		}
		if len(b) > maxJSONBody {
			writeErr(w, r, i18n.Invalid("err.body.too_large", maxJSONBody>>10))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		var m struct {
			Author *string `json:"author"`
		}
		if json.Unmarshal(b, &m) != nil || m.Author == nil {
			next.ServeHTTP(w, r)
			return
		}
		q := r.URL.Query()
		body, inURL := strings.TrimSpace(*m.Author), strings.TrimSpace(q.Get("author"))
		if body != "" && inURL != "" && body != inURL {
			writeErr(w, r, i18n.Invalid("err.auth.author_differs", inURL, body))
			return
		}
		if body != "" && inURL == "" {
			q.Set("author", body)
			r.URL.RawQuery = q.Encode()
		}
		next.ServeHTTP(w, r)
	})
}

// пока есть жетоны, проверка сразу; после — очередь, и limited получает только неверная попытка или переполнивший очередь.
// mark — метка знакомого браузера: пока в её ведре есть жетоны, чужие ведра и очереди попытку не задерживают.
func (c Config) checkLogin(r *http.Request, login, mark string) (u *service.UserDTO, limited bool) {
	_, limited = c.checkAttempt(r, login, mark, func() bool {
		u = c.identify(r)
		return u != nil
	})
	return u, limited
}

// one budget for a wrong password and a wrong code
func (c Config) checkAttempt(r *http.Request, login, mark string, try func() bool) (ok, limited bool) {
	if c.Limiter == nil {
		return try(), false
	}
	ip := limitKey(c.clientIP(r))
	if mark != "" && c.knownLimiter != nil && c.knownLimiter.Acquire(mark) {
		// попытка числится и за адресом, но отказать по нему ей нельзя
		counted := c.Limiter.Acquire(ip)
		if ok = try(); ok {
			c.knownLimiter.Refund(mark)
			if counted {
				c.Limiter.Refund(ip)
			}
		}
		return ok, false
	}
	if len(login) > 64 { // ключ выбирает клиент: длинный не должен занимать память
		login = login[:64]
	}
	var taken []func()
	free := c.Limiter.Acquire(ip)
	if free {
		taken = append(taken, func() { c.Limiter.Refund(ip) })
		if login != "" && c.loginLimiter != nil {
			if free = c.loginLimiter.Acquire(login); free {
				taken = append(taken, func() { c.loginLimiter.Refund(login) })
			}
		}
	}
	if !free {
		// один адрес держит в очереди логина не больше одной попытки и не вытесняет остальных
		done, queued := c.Limiter.Slow(r.Context(), "ip:"+ip, c.Limiter.slow)
		if !queued {
			return false, true
		}
		defer done()
		if login != "" {
			done, queued := c.Limiter.Slow(r.Context(), "login:"+login, c.Limiter.slowLogin)
			if !queued {
				return false, true
			}
			defer done()
		}
	}
	if ok = try(); ok {
		for _, refund := range taken {
			refund()
		}
	}
	return ok, !free
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{call .T "title.login"}} · Doska</title><link rel="stylesheet" href="/static/style.css"></head>
<body><main class="login">
<h1>Doska</h1>
<form method="post" action="/login">
  <label>{{call .T "login.username"}} <input type="text" name="username" autocomplete="username" autofocus></label>
  <label>{{call .T "login.password"}} <input type="password" name="password" autocomplete="current-password" required></label>
  <input type="hidden" name="next" value="{{.Next}}">
  {{if .Bad}}<p class="bad">{{.Bad}}</p>{{end}}
  <button>{{call .T "login.submit"}}</button>
</form>
{{range .Links}}<a class="sso" href="{{.URL}}">{{call $.T "login.sso" .Label}}</a>
{{end}}<form class="lang" method="get" action="/login"><input type="hidden" name="next" value="{{.Next}}"><button name="lang" value="{{.Other}}" title="{{call .T "top.lang.hint" (call .T (printf "lang.%s" .Other))}}">{{.OtherUpper}}</button></form>
<p class="muted small">{{call .T "login.note"}}</p>
<p class="small"><a href="https://github.com/menkar-dev/doska" target="_blank" rel="noopener noreferrer">{{call .T "foot.source"}}</a></p>
</main></body></html>`))

type loginLink struct{ URL, Label string }

func (c Config) loginData(r *http.Request, next, bad string) map[string]any {
	var links []loginLink
	for _, p := range c.Providers {
		if rp, ok := p.(RedirectProvider); ok {
			path, label := rp.Link()
			links = append(links, loginLink{path + "?next=" + url.QueryEscape(next), label})
		}
	}
	lang := langOf(r)
	other := i18n.LangRU
	if lang == i18n.LangRU {
		other = i18n.LangEN
	}
	return map[string]any{"Next": next, "Bad": bad, "Links": links, "Lang": lang,
		"Other": other, "OtherUpper": strings.ToUpper(other),
		"T": func(key string, args ...any) string { return i18n.Tr(lang, key, args...) }}
}

// только свой путь: браузер выбрасывает табы и переводы строк из URL, и «/<таб>/evil» стал бы «//evil»
func safeNext(v string) string {
	if len(v) == 0 || v[0] != '/' || (len(v) > 1 && (v[1] == '/' || v[1] == '\\')) {
		return "/"
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] == 0x7f || v[i] == '\\' {
			return "/"
		}
	}
	return v
}

// номер входа всегда новый (от фиксации сессии)
func (c Config) startSession(w http.ResponseWriter, r *http.Request, u *service.UserDTO, next string, signedIn func()) {
	if _, allowed := c.sessionCookieName(r); !allowed {
		barePage(w, r, http.StatusForbidden, i18n.Tr(langOf(r), "errpage.https_only"))
		return
	}
	c.dropSession(r)
	now := time.Now()
	id, err := c.auth.OpenSession(r.Context(), u.ID, false, now, now.Add(service.SessionIdle))
	if errors.Is(err, service.ErrSecondStep) {
		c.askCode(w, r, u, next)
		return
	}
	if errors.Is(err, service.ErrBadLogin) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		uiErr(w, r, fmt.Errorf("session: %w", err))
		return
	}
	c.setSessionCookie(w, r, id, now)
	if signedIn != nil {
		signedIn()
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (c Config) dropSession(r *http.Request) {
	name, _ := c.sessionCookieName(r)
	if ck, err := r.Cookie(name); err == nil {
		if old, ok := parseSession(c.SessionKey, ck.Value, time.Now()); ok {
			if err := c.auth.CloseSession(r.Context(), old); err != nil {
				log.Printf("вход: прежняя сессия не закрыта: %v", err)
			}
		}
	}
}

func (c Config) setSessionCookie(w http.ResponseWriter, r *http.Request, id string, now time.Time) {
	name, _ := c.sessionCookieName(r)
	exp := now.Add(service.SessionTTL)
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: sessionCookie(c.SessionKey, id, now, exp), Path: "/",
		Expires: exp, MaxAge: int(service.SessionTTL / time.Second), HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: c.secure(r),
	})
}

func (c Config) routesLogin(mux Mux) {
	for _, p := range c.Providers {
		if rp, ok := p.(RedirectProvider); ok {
			rp.Routes(triedMux{mux, c}, func(w http.ResponseWriter, r *http.Request, id *Identity) {
				u := c.resolve(r, rp, id)
				if u == nil {
					msg := i18n.Tr(langOf(r), "login.sso_failed")
					if id != nil {
						msg = i18n.Tr(langOf(r), "login.sso_unlinked", rp.Name(), id.Subject)
					}
					renderSecond(w, http.StatusUnauthorized, loginPage, c.loginData(r, "/", msg))
					return
				}
				if c.Limiter != nil {
					c.Limiter.Refund(limitKey(c.clientIP(r)))
				}
				c.startSession(w, r, u, safeNext(id.Next), nil)
			})
		}
	}
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if l := r.URL.Query().Get("lang"); l != "" {
			setLang(w, r, l, c.secure(r))
			http.Redirect(w, r, "/login?next="+url.QueryEscape(safeNext(r.URL.Query().Get("next"))), http.StatusSeeOther)
			return
		}
		if via, _, _, _, _ := c.authorize(r); via != viaNone {
			http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		loginPage.Execute(w, c.loginData(r, safeNext(r.URL.Query().Get("next")), ""))
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		next := safeNext(r.PostFormValue("next"))
		if c.noAuth {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		page := func(code int, msg string) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(code)
			loginPage.Execute(w, c.loginData(r, next, msg))
		}
		// до проверки пароля: хэш считать незачем
		if _, allowed := c.sessionCookieName(r); !allowed {
			barePage(w, r, http.StatusForbidden, i18n.Tr(langOf(r), "errpage.https_only"))
			return
		}
		login := service.NormUsername(r.PostFormValue("username"))
		mark := c.knownMark(r, login)
		u, limited := c.checkLogin(r, login, mark)
		if u == nil {
			if limited {
				w.Header().Set("Retry-After", "30")
				page(http.StatusTooManyRequests, i18n.Tr(langOf(r), "login.too_many"))
				return
			}
			page(http.StatusUnauthorized, i18n.Tr(langOf(r), "login.bad"))
			return
		}
		var signedIn func()
		if u.Username == login && c.knownLimiter != nil {
			signedIn = func() { c.setKnownMark(w, r, u, mark) }
		}
		c.startSession(w, r, u, next, signedIn)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		// отзыв на сервере: унесённая cookie больше не пускает
		name, _ := c.sessionCookieName(r)
		if ck, err := r.Cookie(name); err == nil {
			if id, ok := parseSession(c.SessionKey, ck.Value, time.Now()); ok {
				c.auth.CloseSession(r.Context(), id)
			}
		}
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: c.secure(r)})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}
