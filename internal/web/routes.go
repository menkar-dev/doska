package web

import (
	"net/http"
	"strings"
)

const (
	apiV1     = "/api/v1"
	apiLegacy = "/api"
)

// route — один маршрут REST: метод и путь без префикса версии.
type route struct{ Method, Path string }

// Mux — регистрация маршрутов. Всё идёт через неё: так тест обходит каждый адрес и проверяет, что он
// закрыт без входа.
type Mux interface {
	Handle(string, http.Handler)
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

type recMux struct {
	*http.ServeMux
	patterns []string
}

func (m *recMux) Handle(p string, h http.Handler) {
	m.patterns = append(m.patterns, p)
	m.ServeMux.Handle(p, h)
}

func (m *recMux) HandleFunc(p string, h func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, p)
	m.ServeMux.HandleFunc(p, h)
}

// router — единая таблица REST: каждый маршрут регистрируется под /api/v1/<имя> и под
// старым /api/<имя> с тем же обработчиком. Единственное переименование — issues → tasks.
type router struct {
	*recMux
	table []route
}

// api принимает "METHOD /ресурс/..." (с именами v1) и регистрирует обе формы.
func (rt *router) api(pattern string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	rt.table = append(rt.table, route{method, path})
	rt.HandleFunc(method+" "+apiV1+path, h)
	rt.HandleFunc(method+" "+apiLegacy+legacyPath(path), h)
}

// legacyPath — имя ресурса в старой схеме.
func legacyPath(p string) string {
	if p == "/issues" || strings.HasPrefix(p, "/issues/") {
		return "/tasks" + p[len("/issues"):]
	}
	return p
}

// canonAPIPath сводит v1-путь и старый к одному виду (/api/tasks/...): по нему работают
// проверки и привязка курсора, чтобы обе формы вели себя одинаково.
func canonAPIPath(p string) string {
	if rest, ok := strings.CutPrefix(p, apiV1+"/"); ok {
		p = apiLegacy + "/" + rest
		if rest == "issues" || strings.HasPrefix(rest, "issues/") {
			p = apiLegacy + "/tasks" + rest[len("issues"):]
		}
	}
	return p
}

// routed отдаёт таблицу REST тестам; для сервера это обычный обработчик.
type routed struct {
	http.Handler
	table    []route
	patterns []string
}

func (r routed) appRoutes() []route { return r.table }

func (r routed) muxPatterns() []string { return r.patterns }
