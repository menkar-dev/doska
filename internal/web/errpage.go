package web

import (
	"bytes"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// An error page keeps the menu layout, or is bare when the database must not be touched.

// REST, MCP and the health check answer in their own way.
func browserPath(p string) bool {
	return p != "/api" && !strings.HasPrefix(p, "/api/") && p != "/mcp" && p != "/healthz"
}

func errorHeading(lang string, code int) string {
	key := "errpage.h_" + strconv.Itoa(code)
	if _, ok := i18n.Catalogs[i18n.LangEN][key]; !ok {
		key = "errpage.h_other"
	}
	return i18n.Tr(lang, key)
}

func errorText(lang string, code int) string {
	key := "errpage.m_" + strconv.Itoa(code)
	if _, ok := i18n.Catalogs[i18n.LangEN][key]; !ok {
		key = "errpage.m_other"
	}
	return i18n.Tr(lang, key)
}

// only our own address, and never the one that failed
func backURL(r *http.Request) string {
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host != r.Host || u.RequestURI() == r.URL.RequestURI() {
		return "/"
	}
	return safeNext(u.RequestURI())
}

// The pages without the layout need nothing but the language.
func bareTemplate(name, text string) *template.Template {
	return template.Must(template.Must(template.New(name).ParseFS(webFS, "web/brand.html")).Parse(text))
}

var bareTmpl = bareTemplate("bare", `<!doctype html>
<html lang="{{.Lang}}"><head>{{template "head"}}
<title>{{.Heading}} · Doska</title></head>
<body>{{template "bare-top"}}<main class="errpage" role="alert"><h1>{{.Heading}}</h1><p>{{.Message}}</p>
<p><a href="{{.Back}}">{{.BackText}}</a> · <a href="/">{{.HomeText}}</a></p></main></body></html>`)

func barePage(w http.ResponseWriter, r *http.Request, code int, message string) {
	lang := langOf(r)
	var buf bytes.Buffer
	err := bareTmpl.Execute(&buf, map[string]any{"Lang": lang, "Heading": errorHeading(lang, code), "Message": message,
		"Back": backURL(r), "BackText": i18n.Tr(lang, "errpage.back"), "HomeText": i18n.Tr(lang, "errpage.home")})
	if err != nil {
		log.Printf("страница ошибки: %v", err)
	}
	writeHTML(w, code, buf.Bytes())
}

func writeHTML(w http.ResponseWriter, code int, body []byte) {
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	w.Write(body)
}

type errorView struct {
	common
	Heading, Message, Back string
}

// If it fails to build, panics included, the bare page is shown.
func (a *app) errorPage(w http.ResponseWriter, r *http.Request, code int, message string) {
	body := func() (out []byte) {
		if authOf(r) == viaNone { // without a login the menu would show other people's data
			return nil
		}
		defer func() {
			if p := recover(); p != nil {
				log.Printf("страница ошибки: %v", p)
				out = nil
			}
		}()
		c := a.common(r, "error", "")
		c.Title = errorHeading(c.Lang, code)
		b, err := a.execute(a.pg(r).errpage, errorView{c, c.Title, message, backURL(r)})
		if err != nil {
			log.Printf("шаблон: %v", err)
			return nil
		}
		return b
	}()
	if body == nil {
		barePage(w, r, code, message)
		return
	}
	writeHTML(w, code, body)
}

// uiErr, the router's 404 and 405, static files
type browserWriter struct {
	http.ResponseWriter
	a     *app
	r     *http.Request
	wrote bool
	eaten bool // a page was sent instead of the handler's body
}

func (w *browserWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *browserWriter) fail(r *http.Request, code int, message string) {
	w.wrote, w.eaten = true, true
	if fullLoad(r) {
		w.a.count(issue.UsageErrorPage, issue.UsagePeople)
	}
	w.a.errorPage(w.ResponseWriter, r, code, message)
}

func (w *browserWriter) WriteHeader(code int) {
	if w.eaten {
		return
	}
	if code >= 400 && strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		w.fail(w.r, code, errorText(langOf(w.r), code))
		return
	}
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *browserWriter) Write(b []byte) (int, error) {
	if w.eaten {
		return len(b), nil
	}
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// Wraps the routes directly, so login and language are already resolved.
func (a *app) browserErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !browserPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		bw := &browserWriter{ResponseWriter: w, a: a, r: r}
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler || bw.wrote {
				panic(p)
			}
			log.Printf("паника: %v\n%s", p, debug.Stack())
			bw.fail(r, http.StatusInternalServerError, i18n.Tr(langOf(r), "err.internal"))
		}()
		next.ServeHTTP(bw, r)
	})
}
