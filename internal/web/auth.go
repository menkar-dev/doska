package web

// Защита сервиса, доступного не только на 127.0.0.1. Агенты ходят по общему токену,
// люди — по логину и паролю (service/user.go). Слои снаружи внутрь — в newHandler: securityHeaders (CSP), hostGuard (Host
// из ALLOWED_HOSTS — от DNS rebinding), CrossOrigin (CSRF), requireJSON, requireAuth,
// userAuthor, oneAuthor, ownerGuard (по токену нельзя подписаться владельцем или пользователем); неудачные попытки входа
// ограничивает Limiter. /healthz открыт всем слоям: его дёргает HEALTHCHECK контейнера с
// Host 127.0.0.1; отдаёт только «ok» или «degraded», без текстов ошибок.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/mcp"
	"github.com/menkar-dev/doska/internal/service"
)

// Config — то, что задаётся окружением и касается доступа.
type Config struct {
	// Token — общий секрет (TASKBOARD_TOKEN). Пустой — проверки нет вовсе;
	// main запускается так только на loopback.
	Token string
	// SharedMode — принимать ли общий токен в REST и MCP; пусто — on.
	SharedMode SharedTokenMode
	// AllowedHosts — допустимые значения заголовка Host (ALLOWED_HOSTS).
	// "host:port" — точно, "host" — с любым портом, "*" — без проверки.
	AllowedHosts []string
	// auth и users — вход, входы по cookie и пользователи; NewHandler ставит их из сервиса.
	auth   *service.AuthService
	users  *service.UserService
	tokens *service.TokenService
	// Limiter — неудачные попытки входа и неверные Bearer; nil — без лимита.
	Limiter *Limiter
	// TrustForwardedProto — верить X-Forwarded-Proto (TRUST_FORWARDED_PROTO=true),
	// чтобы ставить cookie флаг Secure за TLS-прокси. Без прокси заголовок
	// подделывает кто угодно.
	TrustForwardedProto bool
	// OwnerBearer — разрешить запись от имени владельца по токену
	// (TASKBOARD_OWNER_BEARER=true). По умолчанию владелец — только интерфейс.
	OwnerBearer bool
	// loginLimiter — неудачные входы на логин со всех адресов; NewHandler ставит его рядом с Limiter.
	loginLimiter *Limiter
	// Providers — провайдеры входа сверх встроенных (логин и пароль, общий токен); опрашиваются после них.
	Providers []IdentityProvider
}

const authCookie = "taskboard_auth"

// loginBurstFactor — во сколько раз ведро логина со всех адресов шире ведра одного адреса.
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

// LoopbackOnly — адрес LISTEN_ADDR принимает соединения только с этой машины.
// ":8080" (все интерфейсы) — нет.
func LoopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// splitHost — «host:port» или «host» (в том числе IPv6: «[::1]:8095», «[::1]»,
// «::1») в нормальную форму: хост без скобок в нижнем регистре и порт.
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
		if r.URL.Path != "/healthz" && !hostAllowed(allowed, r.Host) {
			// Не JSON намеренно: сюда приходят браузеры с чужим именем. REST и MCP — текстом, как было.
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

// cspPolicy: скрипты и стили только свои; inline-стили остаются ради
// style="width:…" полосок прогресса и цветов меток. Ни фреймов, ни чужих форм.
const cspPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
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

// Cookie: «v2.<сессия>.<выдана>.<истекает>.<подпись>». Подпись — HMAC от
// токена, поэтому смена токена гасит все входы; срок — в самой cookie и в
// строке сессии; выход удаляет строку (AuthService.CloseSession), и cookie мертва, даже
// если её унесли из браузера.
const cookieVersion = "v2"

func sessionKey(token string) []byte {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("taskboard ui session v2"))
	return m.Sum(nil)
}

func signSession(token, payload string) string {
	m := hmac.New(sha256.New, sessionKey(token))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

func sessionCookie(token, id string, issued, expires time.Time) string {
	payload := fmt.Sprintf("%s.%s.%d.%d", cookieVersion, id, issued.Unix(), expires.Unix())
	return payload + "." + signSession(token, payload)
}

// parseSession проверяет подпись и срок; возвращает номер сессии.
func parseSession(token, v string, now time.Time) (string, bool) {
	i := strings.LastIndexByte(v, '.')
	if i < 0 {
		return "", false
	}
	payload, sig := v[:i], v[i+1:]
	if !equalSecret(sig, signSession(token, payload)) {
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

// equalSecret сравнивает за постоянное время и не выдаёт длину: сравниваются
// хэши одинаковой длины.
func equalSecret(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1 && got != ""
}

// Как запрос доказал право: нет права, токеном (агент, скрипт), cookie
// интерфейса или токена в сервисе нет вовсе (только loopback).
type authVia int

const (
	viaNone authVia = iota
	viaBearer
	viaCookie
	viaOpen
)

type viaKey struct{}

// tokenUserKey — пользователь личного токена в контексте запроса.
type tokenUserKey struct{}

func authOf(r *http.Request) authVia {
	v, _ := r.Context().Value(viaKey{}).(authVia)
	return v
}

// tokenUserOf — пользователь личного токена; nil — общий токен, cookie или без токена.
func tokenUserOf(r *http.Request) *service.UserDTO {
	u, _ := r.Context().Value(tokenUserKey{}).(*service.UserDTO)
	return u
}

// sharedBearer — запрос по общему TASKBOARD_TOKEN.
func sharedBearer(r *http.Request) bool { return authOf(r) == viaBearer && tokenUserOf(r) == nil }

// authorize — как запрос доказал право. bearerBad — заголовок был, но токен не тот (неудачная
// попытка). cookie принимается только для страниц и /api: /mcp для
// агентов, ему нужен заголовок. По cookie возвращается пользователь сессии, по личному токену — его владелец
// (personal == true).
func (c Config) authorize(r *http.Request) (via authVia, u *service.UserDTO, personal, bearerBad bool) {
	if c.Token == "" {
		return viaOpen, nil, false, false
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		v = strings.TrimSpace(v)
		if equalSecret(v, c.Token) && c.sharedMode() != SharedOff {
			return viaBearer, nil, false, false
		}
		if c.tokens != nil && service.LooksLikePersonalToken(v) {
			if u, ok := c.tokens.Authenticate(r.Context(), v); ok {
				return viaBearer, u, true, false
			}
		}
		return viaNone, nil, false, true
	}
	if r.URL.Path == "/mcp" {
		return viaNone, nil, false, false
	}
	if ck, err := r.Cookie(authCookie); err == nil {
		id, ok := parseSession(c.Token, ck.Value, time.Now())
		if ok {
			if u, ok := c.auth.SessionUser(r.Context(), id, time.Now()); ok {
				return viaCookie, u, false, false
			}
		}
	}
	return viaNone, nil, false, false
}

// open — пути без токена: живость, статика (для страницы входа) и сам вход.
func open(path string) bool {
	return path == "/healthz" || path == "/login" || path == "/lang" || strings.HasPrefix(path, "/static/") ||
		strings.HasPrefix(path, "/login/")
}

func (c Config) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		spent := c.Limiter != nil && r.Header.Get("Authorization") != ""
		if spent && !c.Limiter.Acquire(clientIP(r)) {
			tooMany(w, r)
			return
		}
		via, u, personal, bad := c.authorize(r)
		// Не подбор, а не переведённый агент: жетон лимитера не тратит, иначе вместо подсказки увидел бы 429.
		refused := bad && c.sharedRefused(r)
		if spent && (!bad || refused) {
			c.Limiter.Refund(clientIP(r))
		}
		if via != viaNone || open(r.URL.Path) {
			ctx := context.WithValue(r.Context(), viaKey{}, via)
			if personal {
				ctx = context.WithValue(ctx, tokenUserKey{}, u)
			}
			if u != nil {
				p, err := c.auth.PrincipalFor(ctx, u)
				if err != nil {
					logAccessFailure(r, u.Username, err)
					writeKey(w, r, http.StatusInternalServerError, "err.auth.internal")
					return
				}
				if personal && u.Kind == service.KindAgent {
					ctx = service.WithWriter(ctx, p)
				} else {
					ctx = service.WithPrincipal(ctx, p)
				}
			}
			if via == viaBearer && !personal && c.sharedMode() == SharedWarn && !open(r.URL.Path) {
				use := &sharedUse{}
				ctx = context.WithValue(ctx, sharedUseKey{}, use)
				defer func() {
					c.countLegacy(service.LegacyAll)
					logShared(true, r, use)
				}()
			}
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="doska"`)
			if refused {
				logShared(false, r, &sharedUse{})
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

func tooMany(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "30")
	writeKey(w, r, http.StatusTooManyRequests, "err.auth.too_many_logins")
}

// isUserName — имя занято учётной записью (owner — тоже она): по токену под ним не подписаться.
func (c Config) isUserName(ctx context.Context, name string) bool {
	return c.users != nil && c.users.Exists(ctx, name)
}

// actor — кто пишет этим запросом: канал и права, по которым сервис решает про подпись и чужие записи.
func (c Config) actor(r *http.Request) service.Actor {
	a := service.Actor{Via: service.ViaUI, Admin: service.IsAdmin(r.Context()), Principal: service.PrincipalOf(r.Context()), OwnerBearer: c.OwnerBearer}
	if a.Principal != nil {
		a.Name = a.Principal.Name
	}
	if u := tokenUserOf(r); u != nil {
		a.Name, a.Personal = u.Author, true
	}
	if r.URL.Path == "/mcp" {
		a.Via = service.ViaMCP
	} else if authOf(r) == viaBearer {
		a.Via = service.ViaREST
	}
	return a
}

// withActor кладёт актёра в контекст: дальше обработчики и сервис берут его оттуда.
func (c Config) withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(service.WithActor(r.Context(), c.actor(r))))
	})
}

// ownerGuard — от имени владельца и любого пользователя пишет только интерфейс (cookie); запись по
// токену подписывается своим именем, иначе журнал врал бы, кто что решил. Пустой author и есть
// владелец; исключение — TASKBOARD_OWNER_BEARER=true.
func (c Config) ownerGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		// Автор уже сведён в ?author= (oneAuthor): тот же, кого запишут обработчики.
		author := r.URL.Query().Get("author")
		noteShared(r.Context(), author, "")
		if !sharedBearer(r) || r.Method == http.MethodGet || r.Method == http.MethodHead ||
			strings.HasPrefix(canonAPIPath(r.URL.Path), "/api/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		isUser := func(a string) bool { return c.isUserName(r.Context(), a) }
		if service.CheckAuthor(c.actor(r), author, isUser) != service.AuthorOK {
			writeKey(w, r, http.StatusForbidden, "err.auth.signed_as_user")
			return
		}
		// Справочник и учёт — только после удавшейся записи: опечатка или отказ не заводят агента-фантома.
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		if sw.code < 400 {
			c.countLegacy(author)
			c.ensureAgent(r.Context(), author)
		}
	})
}

// mcpGuard — то же для /mcp: author в аргументах вызова не может быть именем пользователя.
// Читает тело целиком (потолок задаёт MaxBytesHandler снаружи) и отдаёт его дальше.
func (c Config) mcpGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(mcp.SignedAsHeader)
		r.Header.Del(mcp.PersonalHeader)
		r.Header.Del(mcp.SharedHeader)
		r.Header.Del(mcp.WriterHeader)
		if u := tokenUserOf(r); u != nil {
			// Личный токен MCP — только агенту: принципал человека до инструментов SDK не доходит, и он увидел бы
			// чужие проекты. Подпись вызовов — по заголовку (mcp.signByToken).
			if u.Kind != service.KindAgent {
				writeKey(w, r, http.StatusForbidden, "err.tokens.mcp_agents_only")
				return
			}
			r.Header.Set(mcp.SignedAsHeader, url.QueryEscape(u.Author))
			r.Header.Set(mcp.PersonalHeader, "1")
			r.Header.Set(mcp.WriterHeader, strconv.FormatInt(u.ID, 10))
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
			// Второй рубеж к заголовку подписи: чужое имя по личному токену отсекается и здесь.
			for _, call := range calls {
				if a := strings.TrimSpace(call.Params.Arguments.Author); mcp.SignedTool(call.Params.Name) && a != "" && a != personal.Author {
					writeKey(w, r, http.StatusForbidden, "err.auth.token_author", a, personal.Author)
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
		// Учёт и справочник — после удавшегося вызова, в обёртке инструмента (mcp.addTool).
		r.Header.Set(mcp.SharedHeader, "1")
		next.ServeHTTP(w, r)
	})
}

// statusWriter запоминает код ответа обработчика.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// countLegacy учитывает запрос по общему токену (кто ещё не перешёл на личный).
func (c Config) countLegacy(author string) {
	if c.tokens != nil {
		c.tokens.CountLegacy(strings.TrimSpace(author))
	}
}

// ensureAgent заносит новое имя подписи в справочник; сбой не отказывает в записи — имя примется, как раньше.
func (c Config) ensureAgent(ctx context.Context, author string) {
	if author = strings.TrimSpace(author); author == "" || c.users == nil {
		return
	}
	if err := c.users.EnsureAgent(ctx, author); err != nil {
		log.Printf("справочник: имя подписи не записано: %v", err)
	}
}

// userAuthor — запись из интерфейса подписывается именем вошедшего: ?author= принудительно его.
// Владелец остаётся под своей подписью — прежняя история и права не меняются. Запись по личному токену
// подписывается именем токена: чужое имя в ?author= — 403 (в теле — 400 у oneAuthor).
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

// ownerAuthor — запись из интерфейса владельца без подписи подписывается владельцем: интерфейс автора не шлёт,
// подпись — от сессии. Стоит после oneAuthor, когда author из тела уже в адресе. Без токена (только loopback)
// интерфейс отличается от скрипта по Sec-Fetch-Site: его ставит браузер, а пустой author скрипта остаётся «api».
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

// oneAuthor — у записи один автор: author из тела переносится в адрес, расхождение — 400. Иначе
// {"author":"bot"} + ?author=владелец обошли бы ownerGuard. Тело загрузки — файл, а не JSON:
// автор только из ?author=.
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

// loginPage — страница входа; T — перевод на язык запроса (i18n.go).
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
<form class="lang" method="post" action="/lang"><input type="hidden" name="next" value="{{.URI}}"><button name="lang" value="{{.Other}}" title="{{call .T "top.lang.hint" (call .T (printf "lang.%s" .Other))}}">{{.OtherUpper}}</button></form>
<p class="muted small">{{call .T "login.note"}}</p>
</main></body></html>`))

// loginData — данные страницы входа: язык, перевод и переключатель языка.
func loginData(r *http.Request, next, bad string) map[string]any {
	lang := langOf(r)
	other := i18n.LangRU
	if lang == i18n.LangRU {
		other = i18n.LangEN
	}
	return map[string]any{"Next": next, "Bad": bad, "Lang": lang, "URI": r.URL.RequestURI(),
		"Other": other, "OtherUpper": strings.ToUpper(other),
		"T": func(key string, args ...any) string { return i18n.Tr(lang, key, args...) }}
}

// safeNext — куда вернуться после входа: только свой путь. Отсекаются «//», «/\» и управляющие
// байты: браузер выбрасывает \t и \n из URL, и «/\t/evil» стал бы «//evil».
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

func (c Config) secure(r *http.Request) bool {
	return r.TLS != nil || (c.TrustForwardedProto && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

// startSession открывает вход пользователю и ставит cookie. Прежняя сессия этого браузера закрывается:
// номер входа всегда новый (от фиксации сессии).
func (c Config) startSession(w http.ResponseWriter, r *http.Request, u *service.UserDTO, next string) {
	if ck, err := r.Cookie(authCookie); err == nil {
		if old, ok := parseSession(c.Token, ck.Value, time.Now()); ok {
			if err := c.auth.CloseSession(r.Context(), old); err != nil {
				log.Printf("вход: прежняя сессия не закрыта: %v", err)
			}
		}
	}
	now := time.Now()
	exp := now.Add(service.SessionTTL)
	id, err := c.auth.OpenSession(r.Context(), u.ID, now, exp)
	if err != nil {
		uiErr(w, r, fmt.Errorf("session: %w", err))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: authCookie, Value: sessionCookie(c.Token, id, now, exp), Path: "/",
		Expires: exp, MaxAge: int(service.SessionTTL / time.Second), HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: c.secure(r),
	})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (c Config) routesLogin(mux *http.ServeMux) {
	for _, p := range c.Providers {
		if rp, ok := p.(RedirectProvider); ok {
			rp.Routes(mux, func(w http.ResponseWriter, r *http.Request, id *Identity) {
				u := c.resolve(r, rp, id)
				if u == nil || c.Token == "" {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					w.WriteHeader(http.StatusUnauthorized)
					if err := loginPage.Execute(w, loginData(r, "/", i18n.Tr(langOf(r), "login.bad"))); err != nil {
						log.Printf("страница входа: %v", err)
					}
					return
				}
				c.startSession(w, r, u, "/")
			})
		}
	}
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if via, _, _, _ := c.authorize(r); via != viaNone {
			http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		loginPage.Execute(w, loginData(r, safeNext(r.URL.Query().Get("next")), ""))
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		next := safeNext(r.PostFormValue("next"))
		if c.Token == "" {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		page := func(code int, msg string) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(code)
			loginPage.Execute(w, loginData(r, next, msg))
		}
		ip := clientIP(r)
		login := service.NormUsername(r.PostFormValue("username"))
		// Вёдра: адрес; пара (логин, адрес) — посторонний не запирает чужой вход; логин целиком — перебор одного
		// логина с многих адресов (ведро шире, чтобы запереть его чужими попытками было дорого).
		type spend struct {
			l   *Limiter
			key string
		}
		var spent []spend
		if c.Limiter != nil {
			spent = []spend{{c.Limiter, ip}, {c.Limiter, "login:" + login + "@" + ip}}
			if c.loginLimiter != nil && login != "" {
				spent = append(spent, spend{c.loginLimiter, login})
			}
			for i, s := range spent {
				if !s.l.Acquire(s.key) {
					for _, got := range spent[:i] {
						got.l.Refund(got.key)
					}
					w.Header().Set("Retry-After", "30")
					page(http.StatusTooManyRequests, i18n.Tr(langOf(r), "login.too_many"))
					return
				}
			}
		}
		u := c.identify(r)
		if u == nil {
			page(http.StatusUnauthorized, i18n.Tr(langOf(r), "login.bad"))
			return
		}
		for _, s := range spent {
			s.l.Refund(s.key)
		}
		c.startSession(w, r, u, next)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		// Отзыв на сервере: та же cookie, унесённая из браузера, больше не пускает.
		if ck, err := r.Cookie(authCookie); err == nil {
			if id, ok := parseSession(c.Token, ck.Value, time.Now()); ok {
				c.auth.CloseSession(r.Context(), id)
			}
		}
		http.SetCookie(w, &http.Cookie{Name: authCookie, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: c.secure(r)})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}

// Limiter — ведро жетонов на адрес: каждая неудачная попытка (вход, неверный
// Bearer) тратит жетон, жетоны возвращаются по одному в refill.
type Limiter struct {
	mu     sync.Mutex
	burst  float64
	refill time.Duration
	now    func() time.Time
	ips    map[string]*bucket
}

type bucket struct {
	left float64
	at   time.Time
}

func NewLimiter(burst int, refill time.Duration) *Limiter {
	return &Limiter{burst: float64(burst), refill: refill, now: time.Now, ips: map[string]*bucket{}}
}

func (l *Limiter) get(ip string) *bucket {
	now := l.now()
	b := l.ips[ip]
	if b == nil {
		if len(l.ips) > 4096 { // уборка: полные вёдра ничего не помнят
			for k, v := range l.ips {
				if v.left+float64(now.Sub(v.at))/float64(l.refill) >= l.burst {
					delete(l.ips, k)
				}
			}
		}
		b = &bucket{left: l.burst, at: now}
		l.ips[ip] = b
	}
	b.left = min(l.burst, b.left+float64(now.Sub(b.at))/float64(l.refill))
	b.at = now
	return b
}

// Allow — можно ли ещё пробовать с этого адреса.
func (l *Limiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.get(ip).left >= 1
}

// Acquire списывает жетон сразу и атомарно: параллельная пачка попыток не проходит мимо burst.
// Успешная проверка возвращает жетон (Refund).
func (l *Limiter) Acquire(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key)
	if b.left < 1 {
		return false
	}
	b.left--
	return true
}

func (l *Limiter) Refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key)
	b.left = min(l.burst, b.left+1)
}

// Fail — неудачная попытка.
func (l *Limiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(ip)
	b.left = max(0, b.left-1)
}

// clientIP — адрес соединения. X-Forwarded-For не читается: перед сервисом
// нет прокси, а подделать заголовок может кто угодно.
func clientIP(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}
