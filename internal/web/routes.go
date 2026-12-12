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

// router — единая таблица REST: каждый маршрут регистрируется под /api/v1/<имя> и под
// старым /api/<имя> с тем же обработчиком. Единственное переименование — issues → tasks.
type router struct {
	*http.ServeMux
	table []route
}

// api принимает "METHOD /ресурс/..." (с именами v1) и регистрирует обе формы.
func (rt *router) api(pattern string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	rt.table = append(rt.table, route{method, path})
	rt.ServeMux.HandleFunc(method+" "+apiV1+path, h)
	rt.ServeMux.HandleFunc(method+" "+apiLegacy+legacyPath(path), h)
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
	table []route
}

func (r routed) appRoutes() []route { return r.table }
