package main

// Защита сервиса, которому предстоит жить не только на 127.0.0.1 ноутбука, а
// на хосте в LAN, доступном по Nebula. Учёток нет, есть один общий токен.
// Слои снаружи внутрь (newHandler):
//
//	securityHeaders  CSP и прочие заголовки на каждый ответ;
//	hostGuard        Host из списка ALLOWED_HOSTS — от DNS rebinding;
//	CrossOrigin      чужой Origin / Sec-Fetch-Site на записи — 403 (CSRF);
//	requireJSON      запись под /api только с Content-Type: application/json;
//	requireAuth      токен на /api и /mcp, сессия (cookie) для страниц и /api;
//	                 неудачные попытки ограничены ведром жетонов на адрес;
//	oneAuthor        автор записи — из одного места: ?author= и author в теле
//	                 сводятся в адрес, расходятся — 400;
//	ownerGuard       по токену нельзя подписаться владельцем.
//
// /healthz открыт всем слоям: его дёргает HEALTHCHECK контейнера изнутри,
// с Host 127.0.0.1:8080, а отдаёт он только «ok» или «degraded» — без имён
// файлов и текстов ошибок (они — в /api/summary, за токеном).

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
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config — то, что задаётся окружением и касается доступа.
type Config struct {
	// Token — общий секрет (TASKBOARD_TOKEN). Пустой — проверки нет вовсе;
	// main запускается так только на loopback.
	Token string
	// AllowedHosts — допустимые значения заголовка Host (ALLOWED_HOSTS).
	// "host:port" — точно, "host" — с любым портом, "*" — без проверки.
	AllowedHosts []string
	// Sessions — где помнятся выданные входы (база); nil — только подпись и
	// срок, без отзыва (тесты без хранилища).
	Sessions SessionStore
	// Limiter — неудачные попытки входа и неверные Bearer; nil — без лимита.
	Limiter *Limiter
	// TrustForwardedProto — верить X-Forwarded-Proto (TRUST_FORWARDED_PROTO=true),
	// чтобы ставить cookie флаг Secure за TLS-прокси. Без прокси заголовок
	// подделывает кто угодно.
	TrustForwardedProto bool
	// OwnerBearer — разрешить запись от имени владельца по токену
	// (TASKBOARD_OWNER_BEARER=true). По умолчанию владелец — только интерфейс.
	OwnerBearer bool
}

const authCookie = "taskboard_auth"

func parseHosts(v string) []string {
	var out []string
	for _, h := range strings.Split(v, ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// loopbackOnly — адрес LISTEN_ADDR принимает соединения только с этой машины.
// ":8080" (все интерфейсы) — нет.
func loopbackOnly(addr string) bool {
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
			// Текст не JSON намеренно: сюда приходят браузеры с чужим именем.
			http.Error(w, "403: Host "+r.Host+" не в ALLOWED_HOSTS", http.StatusForbidden)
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
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "запрос с чужого сайта отклонён (CSRF)"})
	}))
	return p.Handler(next)
}

// ---------- сессия интерфейса ----------

// Cookie: «v2.<сессия>.<выдана>.<истекает>.<подпись>». Подпись — HMAC от
// токена, поэтому смена токена гасит все входы; срок — в самой cookie и в
// строке сессии; выход удаляет строку (SessionStore), и cookie мертва, даже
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
	if err1 != nil || err2 != nil || issued > now.Unix()+60 || exp <= now.Unix() || exp-issued > int64(sessionTTL/time.Second) {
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

func authOf(r *http.Request) authVia {
	v, _ := r.Context().Value(viaKey{}).(authVia)
	return v
}

// authorize — как запрос доказал право. bearerBad — заголовок был, но токен
// не тот (это считается неудачной попыткой). cookie принимается только для
// страниц и /api: /mcp — для агентов, ему нужен заголовок.
func (c Config) authorize(r *http.Request) (via authVia, bearerBad bool) {
	if c.Token == "" {
		return viaOpen, false
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		if equalSecret(strings.TrimSpace(v), c.Token) {
			return viaBearer, false
		}
		return viaNone, true
	}
	if r.URL.Path == "/mcp" {
		return viaNone, false
	}
	if ck, err := r.Cookie(authCookie); err == nil {
		id, ok := parseSession(c.Token, ck.Value, time.Now())
		if ok && (c.Sessions == nil || c.Sessions.SessionAlive(r.Context(), id, time.Now())) {
			return viaCookie, false
		}
	}
	return viaNone, false
}

// open — пути без токена: живость, статика (для страницы входа) и сам вход.
func open(path string) bool {
	return path == "/healthz" || path == "/login" || path == "/lang" || strings.HasPrefix(path, "/static/")
}

func (c Config) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.Limiter != nil && r.Header.Get("Authorization") != "" && !c.Limiter.Allow(clientIP(r)) {
			tooMany(w)
			return
		}
		via, bad := c.authorize(r)
		if bad && c.Limiter != nil {
			c.Limiter.Fail(clientIP(r))
		}
		if via != viaNone || open(r.URL.Path) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), viaKey{}, via)))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="taskboard"`)
			msg := "нужен токен: заголовок Authorization: Bearer <TASKBOARD_TOKEN>"
			if r.URL.Path == "/mcp" {
				msg += " (cookie интерфейса для /mcp не годится)"
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msg})
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "30")
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "слишком много неудачных попыток входа — подождите"})
}

// ownerGuard — от имени владельца пишет только интерфейс (cookie). Запись по
// токену подписывается своим именем: author обязателен и не «владелец»
// (если не включено TASKBOARD_OWNER_BEARER=true). Иначе журнал врал бы, кто
// что решил: пустой author у нас и есть владелец.
func (c Config) ownerGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.OwnerBearer || authOf(r) != viaBearer || r.Method == http.MethodGet || r.Method == http.MethodHead ||
			!strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/api/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		// Автор уже сведён в ?author= (oneAuthor): тот же, кого запишут обработчики.
		author := r.URL.Query().Get("author")
		if a := strings.TrimSpace(author); a == "" || normAssignee(a) == owner {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": fmt.Sprintf(
				"по токену пишут своим именем: передайте author (имя агента или скрипта); «%s» — только из интерфейса", owner)})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// oneAuthor — у записи под /api один автор. Обработчики берут его кто из
// тела, кто из адреса (DELETE), а охрана владельца проверяла бы не то же
// самое: тело {"author":"bot"} и ?author=владелец записали бы в журнал
// владельца. Поэтому author из тела переносится в адрес, readJSON кладёт
// автора из адреса в тело, а разные значения в двух местах — отказ.
// Тело загрузки вложения — сам файл, а не JSON, какой бы Content-Type ни
// прислали: автора берём только из ?author=, тело не трогаем.
func oneAuthor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || !strings.HasPrefix(r.URL.Path, "/api/") ||
			r.Body == nil || !isJSON(r) || isUpload(r) {
			next.ServeHTTP(w, r)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
		if err != nil {
			writeErr(w, invalid("тело запроса: %v", err))
			return
		}
		if len(b) > maxJSONBody {
			writeErr(w, invalid("тело запроса больше %d КБ", maxJSONBody>>10))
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
			writeErr(w, invalid("author в адресе (%q) и в теле (%q) расходятся — укажите автора один раз", inURL, body))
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
<title>{{call .T "title.login"}} · taskboard</title><link rel="stylesheet" href="/static/style.css"></head>
<body><main class="login">
<h1>taskboard</h1>
<form method="post" action="/login">
  <label>{{call .T "login.token"}} <input type="password" name="token" autocomplete="current-password" required autofocus></label>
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
	other := langRU
	if lang == langRU {
		other = langEN
	}
	return map[string]any{"Next": next, "Bad": bad, "Lang": lang, "URI": r.URL.RequestURI(),
		"Other": other, "OtherUpper": strings.ToUpper(other),
		"T": func(key string, args ...any) string { return tr(lang, key, args...) }}
}

// safeNext — куда вернуться после входа: только свой путь. Один ведущий «/»,
// за ним не «/» и не «\» (иначе «//чужой.хост»), без управляющих байтов и
// обратных слэшей вовсе — браузер выбрасывает \t и \n из URL, и «/\t/evil»
// превратился бы в «//evil».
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

func (c Config) routesLogin(mux *http.ServeMux) {
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if via, _ := c.authorize(r); via != viaNone {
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
		if c.Limiter != nil && !c.Limiter.Allow(ip) {
			w.Header().Set("Retry-After", "30")
			page(http.StatusTooManyRequests, tr(langOf(r), "login.too_many"))
			return
		}
		if !equalSecret(r.PostFormValue("token"), c.Token) {
			if c.Limiter != nil {
				c.Limiter.Fail(ip)
			}
			page(http.StatusUnauthorized, tr(langOf(r), "login.bad_token"))
			return
		}
		now := time.Now()
		exp := now.Add(sessionTTL)
		id := "local"
		if c.Sessions != nil {
			var err error
			if id, err = c.Sessions.CreateSession(r.Context(), now, exp); err != nil {
				http.Error(w, tr(langOf(r), "login.session_error", err.Error()), http.StatusInternalServerError)
				return
			}
		}
		http.SetCookie(w, &http.Cookie{
			Name: authCookie, Value: sessionCookie(c.Token, id, now, exp), Path: "/",
			Expires: exp, MaxAge: int(sessionTTL / time.Second), HttpOnly: true, SameSite: http.SameSiteStrictMode,
			Secure: c.secure(r),
		})
		http.Redirect(w, r, next, http.StatusSeeOther)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		// Отзыв на сервере: та же cookie, унесённая из браузера, больше не пускает.
		if ck, err := r.Cookie(authCookie); err == nil && c.Sessions != nil {
			if id, ok := parseSession(c.Token, ck.Value, time.Now()); ok {
				c.Sessions.RevokeSession(r.Context(), id)
			}
		}
		http.SetCookie(w, &http.Cookie{Name: authCookie, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: c.secure(r)})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}

// ---------- ограничение неудачных попыток ----------

// Limiter — ведро жетонов на адрес: каждая неудачная попытка (вход, неверный
// Bearer) тратит жетон, жетоны возвращаются по одному в refill. Пустое ведро
// — 429 до пополнения. Удачные попытки ничего не тратят.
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
