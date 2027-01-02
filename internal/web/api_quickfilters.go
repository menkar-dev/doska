package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

func (a *app) routesQuickFilters(mux *router) {
	mux.api("GET /quick-filters", a.apiQuickList)
	mux.api("POST /quick-filters", a.apiQuickCreate)
	mux.api("PATCH /quick-filters/{id}", a.apiQuickUpdate)
	mux.api("DELETE /quick-filters/{id}", a.apiQuickDelete)
}

// Without project these are the filters of the whole space.
func (a *app) apiQuickList(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.QuickFilters().List(r.Context(), r.URL.Query().Get("project"))
	reply(w, r, http.StatusOK, map[string]any{"items": v}, err)
}

func (a *app) apiQuickCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project string `json:"project"`
		service.QuickInputDTO
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.QuickFilters().Create(r.Context(), in.Project, in.QuickInputDTO)
	reply(w, r, http.StatusCreated, v, err)
}

func quickID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, i18n.NotFound("err.nf.quick_filter", 0)
	}
	return id, nil
}

func (a *app) apiQuickUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := quickID(r)
	var in service.QuickInputDTO
	if err == nil {
		err = readJSON(r, &in)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.QuickFilters().Update(r.Context(), id, in)
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiQuickDelete(w http.ResponseWriter, r *http.Request) {
	id, err := quickID(r)
	if err == nil {
		err = a.svc.QuickFilters().Delete(r.Context(), id, r.URL.Query().Get("author"))
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}
