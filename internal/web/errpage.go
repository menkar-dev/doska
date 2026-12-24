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
)

// Ошибка в браузере — всегда обычная страница с тем же кодом: внутри раскладки с меню, а где данных
// для неё брать нельзя (до входа, отказ самой раскладки) — простая, без единого обращения к базе.

// browserPath — адрес, который открывает браузер: REST, MCP и проверка живости отвечают по-своему.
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

// backURL — откуда пришли, если это наш же адрес и не тот, что не открылся.
func backURL(r *http.Request) string {
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host != r.Host || u.RequestURI() == r.URL.RequestURI() {
		return "/"
	}
	return safeNext(u.RequestURI())
}

var bareTmpl = template.Must(template.New("bare").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Heading}} · Doska</title><link rel="stylesheet" href="/static/style.css"></head>
<body><main class="errpage" role="alert"><h1>{{.Heading}}</h1><p>{{.Message}}</p>
<p><a href="{{.Back}}">{{.BackText}}</a> · <a href="/">{{.HomeText}}</a></p></main></body></html>`))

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

// errorPage — страница ошибки в раскладке; не собралась (в том числе паникой) — простая.
func (a *app) errorPage(w http.ResponseWriter, r *http.Request, code int, message string) {
	body := func() (out []byte) {
		if authOf(r) == viaNone { // без входа меню показало бы чужие данные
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

// browserWriter перехватывает текстовые отказы (uiErr, 404 и 405 маршрутизатора, статика) и отдаёт страницу.
type browserWriter struct {
	http.ResponseWriter
	a     *app
	r     *http.Request
	wrote bool
	eaten bool // вместо тела обработчика уже отдана страница
}

func (w *browserWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *browserWriter) fail(r *http.Request, code int, message string) {
	w.wrote, w.eaten = true, true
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

// browserErrors стоит вплотную к маршрутам: к этому месту вход и язык уже разобраны.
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
