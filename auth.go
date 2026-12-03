package main

// Защита сервиса, которому предстоит жить не только на 127.0.0.1 ноутбука, а
// на хосте в LAN, доступном по Nebula. Учёток нет, есть один общий токен.
// Слои снаружи внутрь (newHandler):
//
//	securityHeaders  CSP и прочие заголовки на каждый ответ;
//	hostGuard        Host из списка ALLOWED_HOSTS — от DNS rebinding;
//	CrossOrigin      чужой Origin / Sec-Fetch-Site на записи — 403 (CSRF);
//	requireJSON      запись под /api только с Content-Type: application/json;
//	requireAuth      токен на /api и /mcp, cookie для страниц интерфейса.
//
// /healthz открыт всем слоям: его дёргает HEALTHCHECK контейнера изнутри,
// с Host 127.0.0.1:8080, а отдаёт он только «ok» и имя последнего снимка.

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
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

func hostAllowed(allowed []string, host string) bool {
	host = strings.ToLower(host)
	bare := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		bare = h
	}
	for _, a := range allowed {
		if a == "*" || a == host || (!strings.Contains(a, ":") && a == bare) {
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

// cookieValue — что лежит в cookie интерфейса: не сам токен, а HMAC от него.
// Токен из cookie не достать, а смена токена гасит и все cookie.
func cookieValue(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("taskboard ui session v1"))
	return hex.EncodeToString(m.Sum(nil))
}

// equalSecret сравнивает за постоянное время и не выдаёт длину: сравниваются
// хэши одинаковой длины.
func equalSecret(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1 && got != ""
}

// authorized — запрос несёт токен заголовком Authorization: Bearer или
// cookie, выданную страницей входа.
func (c Config) authorized(r *http.Request) bool {
	if c.Token == "" {
		return true
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return equalSecret(strings.TrimSpace(v), c.Token)
	}
	if ck, err := r.Cookie(authCookie); err == nil {
		return equalSecret(ck.Value, cookieValue(c.Token))
	}
	return false
}

// open — пути без токена: живость, статика (для страницы входа) и сам вход.
func open(path string) bool {
	return path == "/healthz" || path == "/login" || strings.HasPrefix(path, "/static/")
}

func (c Config) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.authorized(r) || open(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="taskboard"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"error": "нужен токен: заголовок Authorization: Bearer <TASKBOARD_TOKEN>"})
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Вход · taskboard</title><link rel="stylesheet" href="/static/style.css"></head>
<body><main class="login">
<h1>taskboard</h1>
<form method="post" action="/login">
  <label>Токен доступа <input type="password" name="token" autocomplete="current-password" required autofocus></label>
  <input type="hidden" name="next" value="{{.Next}}">
  {{if .Bad}}<p class="bad">Токен не подошёл.</p>{{end}}
  <button>Войти</button>
</form>
<p class="muted small">Токен — TASKBOARD_TOKEN сервиса. Браузер запомнит вход в cookie на год.</p>
</main></body></html>`))

// safeNext — куда вернуться после входа: только свой путь, не «//чужой.хост».
func safeNext(v string) string {
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.HasPrefix(v, "/\\") {
		return "/"
	}
	return v
}

func (c Config) routesLogin(mux *http.ServeMux) {
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if c.Token == "" || c.authorized(r) {
			http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		loginPage.Execute(w, map[string]any{"Next": safeNext(r.URL.Query().Get("next"))})
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		next := safeNext(r.PostFormValue("next"))
		if c.Token == "" {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		if !equalSecret(r.PostFormValue("token"), c.Token) {
			time.Sleep(500 * time.Millisecond) // перебор с той стороны Nebula — медленно
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			loginPage.Execute(w, map[string]any{"Next": next, "Bad": true})
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: authCookie, Value: cookieValue(c.Token), Path: "/",
			MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteStrictMode,
			Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		})
		http.Redirect(w, r, next, http.StatusSeeOther)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: authCookie, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}
