package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// ЗАВОДИТ агента на каждое имя подписи: где проверяют отказ или состав справочника, берите NewHandler. Имена ghost-* не заводятся.
func newEnrollingHandler(st *store.Store, cfg Config) (http.Handler, error) {
	svc := service.New(st)
	svc.SecondStep().UseSecretKey(testSecretKey)
	svc.SecondStep().Allow(true)
	return newEnrollingHandlerWith(st, svc, cfg)
}

func newEnrollingHandlerWith(st *store.Store, svc *service.Service, cfg Config) (http.Handler, error) {
	h, err := NewHandler(st, svc, cfg)
	if err != nil {
		return nil, err
	}
	return enrolled{st, cfg.Token, h}, nil
}

type enrolled struct {
	st    *store.Store
	token string
	next  http.Handler
}

func (e enrolled) appRoutes() []route { return e.next.(interface{ appRoutes() []route }).appRoutes() }

func (e enrolled) muxPatterns() []string {
	return e.next.(interface{ muxPatterns() []string }).muxPatterns()
}

func (e enrolled) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && (e.token == "" || r.Header.Get("Authorization") == "Bearer "+e.token) {
		e.enrol(r)
	}
	e.next.ServeHTTP(w, r)
}

func (e enrolled) enrol(r *http.Request) {
	names := []string{r.URL.Query().Get("author")}
	if r.Body != nil && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b))
		var m struct {
			Author string `json:"author"`
			Params struct {
				Arguments struct {
					Author string `json:"author"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(b, &m) == nil {
			names = append(names, m.Author, m.Params.Arguments.Author)
		}
	}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || strings.HasPrefix(n, "ghost-") || store.NormAssignee(n) == store.Owner() || len(n) > 200 {
			continue
		}
		if _, found, err := e.st.UserRepo().UserByName(r.Context(), store.NormUsername(n)); err != nil || found {
			continue
		}
		e.st.EnsureAgent(r.Context(), n)
	}
}
