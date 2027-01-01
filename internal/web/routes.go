package web

import (
	"net/http"
	"strings"
)

const (
	apiV1     = "/api/v1"
	apiLegacy = "/api"
)

// without the version prefix
type route struct{ Method, Path string }

// All routes go through it: a test walks each address and checks it is closed without login.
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

// /api/v1/<name> and the old /api/<name>, where only issues was renamed, from tasks
type router struct {
	*recMux
	table []route
}

// "METHOD /resource/..." with v1 names
func (rt *router) api(pattern string, h http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	rt.table = append(rt.table, route{method, path})
	rt.HandleFunc(method+" "+apiV1+path, h)
	rt.HandleFunc(method+" "+apiLegacy+legacyPath(path), h)
}

func legacyPath(p string) string {
	if p == "/issues" || strings.HasPrefix(p, "/issues/") {
		return "/tasks" + p[len("/issues"):]
	}
	return p
}

// checks and cursor binding go by it
func canonAPIPath(p string) string {
	if rest, ok := strings.CutPrefix(p, apiV1+"/"); ok {
		p = apiLegacy + "/" + rest
		if rest == "issues" || strings.HasPrefix(rest, "issues/") {
			p = apiLegacy + "/tasks" + rest[len("issues"):]
		}
	}
	return p
}

type routed struct {
	http.Handler
	table    []route
	patterns []string
}

func (r routed) appRoutes() []route { return r.table }

func (r routed) muxPatterns() []string { return r.patterns }
