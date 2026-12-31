package web

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/qr"
	"github.com/menkar-dev/doska/internal/service"
)

const (
	codePath    = "/login/code"
	secondPath  = "/account/second-step"
	stepVersion = "p1"
)

// what a session that still has to turn the second step on may ask for, compared literally
var enrollRoutes = map[string]bool{
	"GET " + secondPath: true, "POST " + secondPath + "/start": true, "POST " + secondPath + "/confirm": true,
	"POST /logout": true, "POST /lang": true, "GET /login": true,
}

func mayWhileEnrolling(r *http.Request) bool {
	if enrollRoutes[r.Method+" "+r.URL.EscapedPath()] {
		return true
	}
	return r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/static/") && !strings.Contains(r.URL.Path, "..")
}

// The cookie of a right password that still waits for its code. It is not a session and is never read as one.
func (c Config) stepCookieName(r *http.Request) (string, bool) {
	name, allowed := c.sessionCookieName(r)
	return name + "_step", allowed
}

func (c Config) setStepCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	name, allowed := c.stepCookieName(r)
	if !allowed {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: c.secure(r)})
}

func (c Config) askCode(w http.ResponseWriter, r *http.Request, u *service.UserDTO, next string) {
	id, err := c.second.OpenPending(r.Context(), u.ID)
	if err != nil {
		uiErr(w, r, fmt.Errorf("second step: %w", err))
		return
	}
	payload := stepVersion + "." + id
	c.setStepCookie(w, r, payload+"."+signSession(c.SessionKey, payload), int(service.PendingTTL/time.Second))
	http.Redirect(w, r, codePath+"?next="+url.QueryEscape(next), http.StatusSeeOther)
}

func (c Config) pendingID(r *http.Request) (string, bool) {
	name, allowed := c.stepCookieName(r)
	ck, err := r.Cookie(name)
	if err != nil || !allowed {
		return "", false
	}
	i := strings.LastIndexByte(ck.Value, '.')
	if i < 0 || !equalSecret(ck.Value[i+1:], signSession(c.SessionKey, ck.Value[:i])) {
		return "", false
	}
	id, ok := strings.CutPrefix(ck.Value[:i], stepVersion+".")
	return id, ok
}

func (c Config) routesCode(mux Mux) {
	page := func(w http.ResponseWriter, r *http.Request, code int, next, bad string) {
		renderSecond(w, code, codePage, c.loginData(r, next, bad))
	}
	mux.HandleFunc("GET /login/code", func(w http.ResponseWriter, r *http.Request) {
		id, ok := c.pendingID(r)
		if ok {
			_, ok = c.second.PendingUser(r.Context(), id)
		}
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		page(w, r, http.StatusOK, safeNext(r.URL.Query().Get("next")), "")
	})
	mux.HandleFunc("POST /login/code", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		next := safeNext(r.PostFormValue("next"))
		id, ok := c.pendingID(r)
		var u *service.UserDTO
		if ok {
			u, ok = c.second.PendingUser(r.Context(), id)
		}
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		mark := c.knownMark(r, u.Username)
		now := time.Now()
		var session string
		var failed error
		ran := false
		passed, limited := c.checkAttempt(r, u.Username, mark, func() bool {
			ran = true
			session, failed = c.second.Pass(r.Context(), id, r.PostFormValue("code"), now.Add(service.SessionIdle))
			return failed == nil
		})
		var msg *i18n.MsgError
		errors.As(failed, &msg)
		tooMany := func() {
			w.Header().Set("Retry-After", "30")
			page(w, r, http.StatusTooManyRequests, next, i18n.Tr(langOf(r), "login.too_many"))
		}
		switch {
		case !ran:
			tooMany()
		case errors.Is(failed, service.ErrNoPending):
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		case errors.Is(failed, service.ErrPendingSpent):
			c.setStepCookie(w, r, "", -1)
			renderSecond(w, http.StatusUnauthorized, loginPage, c.loginData(r, next, i18n.Tr(langOf(r), msg.Key)))
		case msg != nil && msg.Key == "err.second.paused":
			page(w, r, http.StatusTooManyRequests, next, i18n.Tr(langOf(r), msg.Key, msg.Args...))
		case limited && !passed:
			tooMany()
		case failed != nil && msg == nil:
			uiErr(w, r, failed)
		case failed != nil:
			// whoever has only the password learns nothing about the server
			if msg.Key != "err.second.code" {
				log.Printf("second step: the code of %s was not checked: %v", u.Username, failed)
			}
			page(w, r, http.StatusUnauthorized, next, i18n.Tr(langOf(r), "err.second.code"))
		default:
			c.setStepCookie(w, r, "", -1)
			c.dropSession(r)
			c.setSessionCookie(w, r, session, now)
			if c.knownLimiter != nil {
				c.setKnownMark(w, r, u, mark)
			}
			http.Redirect(w, r, next, http.StatusSeeOther)
		}
	})
}

type secondData struct {
	T      func(string, ...any) string
	Lang   string
	State  *service.SecondStepDTO
	Enroll *service.EnrollmentDTO
	QR     template.HTML
	Codes  []string
	Bad    string
	// a code of the setup did not fit; the secret is not shown a second time
	Retry bool
	// the person can open nothing else yet
	Forced bool
}

func (a *app) routesSecondStep(mux Mux, c Config) {
	render := func(w http.ResponseWriter, r *http.Request, code int, d secondData) {
		lang := langOf(r)
		d.Lang = lang
		d.T = func(key string, args ...any) string { return i18n.Tr(lang, key, args...) }
		if d.State == nil {
			st, err := a.svc.SecondStep().Status(r.Context())
			if err != nil {
				uiErr(w, r, err)
				return
			}
			d.State = st
		}
		if !d.State.Shown {
			uiErr(w, r, i18n.NotFound("err.second.off"))
			return
		}
		d.Forced = d.State.Required && !d.State.On && d.State.HasPassword
		if d.Enroll != nil {
			svg, err := qrSVG(d.Enroll.URI)
			if err != nil {
				log.Printf("second step: %v", err) // the secret is on the page as text too
			}
			d.QR = svg
		}
		renderSecond(w, code, secondPage, d)
	}
	// a wrong password or code is shown on the page; anything else is an error page
	refused := func(w http.ResponseWriter, r *http.Request, err error, d secondData) {
		var msg *i18n.MsgError
		if !errors.As(err, &msg) {
			uiErr(w, r, err)
			return
		}
		d.Bad = i18n.Tr(langOf(r), msg.Key, msg.Args...)
		render(w, r, i18n.ErrCode(err), d)
	}
	// the same buckets as sign-in, kept per account
	limited := func(w http.ResponseWriter, r *http.Request, try func() error) (error, bool) {
		p := service.PrincipalOf(r.Context())
		if p == nil {
			uiErr(w, r, i18n.Forbidden("err.second.signed_in"))
			return nil, false
		}
		key := "pw:" + p.Name
		if a.limiter != nil && !a.limiter.Acquire(key) {
			w.Header().Set("Retry-After", "30")
			render(w, r, http.StatusTooManyRequests, secondData{Bad: i18n.Tr(langOf(r), "login.too_many")})
			return nil, false
		}
		err := try()
		if err == nil && a.limiter != nil {
			a.limiter.Refund(key)
		}
		return err, true
	}
	post := func(path string, h func(w http.ResponseWriter, r *http.Request, keep string)) {
		mux.HandleFunc("POST "+secondPath+path, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
			keep, ok := c.sessionID(r)
			if !ok || authOf(r) != viaCookie {
				uiErr(w, r, i18n.Forbidden("err.second.signed_in"))
				return
			}
			h(w, r, keep)
		})
	}
	mux.HandleFunc("GET /account/second-step", func(w http.ResponseWriter, r *http.Request) {
		render(w, r, http.StatusOK, secondData{})
	})
	post("/start", func(w http.ResponseWriter, r *http.Request, _ string) {
		var e *service.EnrollmentDTO
		err, ok := limited(w, r, func() (err error) {
			e, err = a.svc.SecondStep().Start(r.Context(), r.PostFormValue("password"))
			return err
		})
		switch {
		case !ok:
		case err != nil:
			refused(w, r, err, secondData{})
		default:
			render(w, r, http.StatusOK, secondData{Enroll: e})
		}
	})
	post("/confirm", func(w http.ResponseWriter, r *http.Request, keep string) {
		var codes []string
		err, ok := limited(w, r, func() (err error) {
			codes, err = a.svc.SecondStep().Confirm(r.Context(), keep, r.PostFormValue("code"))
			return err
		})
		switch {
		case !ok:
		case err != nil:
			refused(w, r, err, secondData{Retry: errors.Is(err, service.ErrBadCode)})
		default:
			render(w, r, http.StatusOK, secondData{Codes: codes})
		}
	})
	post("/codes", func(w http.ResponseWriter, r *http.Request, keep string) {
		var codes []string
		err, ok := limited(w, r, func() (err error) {
			codes, err = a.svc.SecondStep().RenewCodes(r.Context(), keep, r.PostFormValue("password"), r.PostFormValue("code"))
			return err
		})
		switch {
		case !ok:
		case err != nil:
			refused(w, r, err, secondData{})
		default:
			render(w, r, http.StatusOK, secondData{Codes: codes})
		}
	})
	post("/off", func(w http.ResponseWriter, r *http.Request, keep string) {
		err, ok := limited(w, r, func() error {
			return a.svc.SecondStep().TurnOff(r.Context(), keep, r.PostFormValue("password"), r.PostFormValue("code"))
		})
		switch {
		case !ok:
		case err != nil:
			refused(w, r, err, secondData{})
		default:
			to := secondPath
			if !a.svc.SecondStep().Allowed() {
				to = "/account"
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
		}
	})
	mux.HandleFunc("POST /settings/users/second-step", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		err := cookieAdmin(r)
		if err == nil {
			on, _ := strconv.ParseBool(r.PostFormValue("required"))
			err = a.svc.SecondStep().Require(r.Context(), on)
		}
		if err != nil {
			uiErr(w, r, err)
			return
		}
		http.Redirect(w, r, "/settings/users#second-step", http.StatusSeeOther)
	})
}

// dark modules on white in any theme, with the quiet zone the standard asks for
func qrSVG(text string) (template.HTML, error) {
	code, err := qr.Encode(text)
	if err != nil {
		return "", err
	}
	var d strings.Builder
	for y := range code.Size {
		for x := range code.Size {
			if code.Dark(x, y) {
				fmt.Fprintf(&d, "M%d %dh1v1h-1z", x+4, y+4)
			}
		}
	}
	n := code.Size + 8
	return template.HTML(fmt.Sprintf(`<svg class="qr" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="%s"/></svg>`,
		n, n, n, n, d.String())), nil
}

func renderSecond(w http.ResponseWriter, code int, t *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := t.Execute(w, data); err != nil {
		log.Printf("second step page: %v", err)
	}
}

const secondHead = `<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{call .T "second.title"}} · Doska</title><link rel="stylesheet" href="/static/style.css"></head>
`

var codePage = template.Must(template.New("code").Parse(secondHead + `<body><main class="login">
<h1>Doska</h1>
<form method="post" action="/login/code">
  <label>{{call .T "second.code"}} <input type="text" name="code" autocomplete="one-time-code" autocapitalize="off" spellcheck="false" required autofocus></label>
  <input type="hidden" name="next" value="{{.Next}}">
  {{if .Bad}}<p class="bad" role="alert">{{.Bad}}</p>{{end}}
  <button>{{call .T "login.submit"}}</button>
</form>
<p class="muted small">{{call .T "second.code_hint"}}</p>
<p class="small"><a href="/login">{{call .T "second.again"}}</a></p>
</main></body></html>`))

var secondPage = template.Must(template.New("second").Parse(secondHead + `<body><main class="login second">
<h1>{{call .T "second.title"}}</h1>
{{if .Forced}}<p class="bad" role="status">{{call .T "second.forced"}}</p>{{end}}
{{if .Bad}}<p class="bad" role="alert">{{.Bad}}</p>{{end}}
{{if .Codes}}
  <p>{{call .T "second.codes_once"}}</p>
  <ul class="codes">{{range .Codes}}<li><code>{{.}}</code></li>{{end}}</ul>
  <p><a class="done" href="/account/second-step">{{call .T "second.codes_saved"}}</a></p>
{{else if .Enroll}}
  <p>{{call .T "second.scan"}}</p>
  {{.QR}}
  <p class="muted small">{{call .T "second.manual"}}</p>
  <p><code class="secret">{{.Enroll.Secret}}</code></p>
  <form method="post" action="/account/second-step/confirm">
    <label>{{call .T "second.first_code"}} <input type="text" name="code" inputmode="numeric" autocomplete="one-time-code" required autofocus></label>
    <button>{{call .T "second.turn_on"}}</button>
  </form>
{{else if .Retry}}
  <form method="post" action="/account/second-step/confirm">
    <label>{{call .T "second.first_code"}} <input type="text" name="code" inputmode="numeric" autocomplete="one-time-code" required autofocus></label>
    <button>{{call .T "second.turn_on"}}</button>
  </form>
  <p class="small"><a href="/account/second-step">{{call .T "second.again"}}</a></p>
{{else if not .State.HasPassword}}
  <p>{{call .T "second.no_password"}}</p>
{{else if .State.On}}
  <p>{{call .T "second.is_on" .State.CodesLeft}}</p>
  <h2>{{call .T "second.new_codes"}}</h2>
  <form method="post" action="/account/second-step/codes">
    <label>{{call .T "login.password"}} <input type="password" name="password" autocomplete="current-password" required></label>
    <label>{{call .T "second.code"}} <input type="text" name="code" autocomplete="one-time-code" required></label>
    <button>{{call .T "second.new_codes_do"}}</button>
  </form>
  <h2>{{call .T "second.off"}}</h2>
  <form method="post" action="/account/second-step/off">
    <label>{{call .T "login.password"}} <input type="password" name="password" autocomplete="current-password" required></label>
    <label>{{call .T "second.code"}} <input type="text" name="code" autocomplete="one-time-code" required></label>
    <button class="quiet">{{call .T "second.off_do"}}</button>
  </form>
{{else}}
  <p>{{call .T "second.about"}}</p>
  {{if .State.HasKey}}
  <form method="post" action="/account/second-step/start">
    <label>{{call .T "login.password"}} <input type="password" name="password" autocomplete="current-password" required></label>
    <button>{{call .T "second.start"}}</button>
  </form>
  {{else}}<p class="bad">{{call .T "err.second.no_key"}}</p>{{end}}
{{end}}
<div class="second-acts">
  {{if not .Forced}}<a href="/account">{{call .T "second.back"}}</a>{{end}}
  <form method="post" action="/logout"><button class="quiet">{{call .T "second.logout"}}</button></form>
</div>
</main></body></html>`))
