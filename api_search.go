package main

import (
	"net/http"
	"strconv"
)

// REST поиска и сохранённых фильтров.
func (a *app) routesSearch(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/search", a.apiSearch)
	mux.HandleFunc("GET /api/filters", a.apiFilters)
	mux.HandleFunc("POST /api/filters", a.apiFilterCreate)
	mux.HandleFunc("GET /api/filters/{id}", a.apiFilterGet)
	mux.HandleFunc("PATCH /api/filters/{id}", a.apiFilterUpdate)
	mux.HandleFunc("DELETE /api/filters/{id}", a.apiFilterDelete)
}

// GET /api/search?jql=…|filter=имя&limit=&archived_projects=1
func (a *app) apiSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := a.store.Search(r.Context(), SearchInput{JQL: q.Get("jql"), Filter: q.Get("filter"),
		ArchivedProjects: truthy(q.Get("archived_projects")), Limit: limit})
	reply(w, http.StatusOK, res, err)
}

func (a *app) apiFilters(w http.ResponseWriter, r *http.Request) {
	fs, err := a.store.Filters(r.Context())
	reply(w, http.StatusOK, map[string]any{"filters": fs}, err)
}

func (a *app) apiFilterGet(w http.ResponseWriter, r *http.Request) {
	f, err := a.store.FilterByRef(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, f, err)
}

// POST /api/filters {"name","jql","author"}
func (a *app) apiFilterCreate(w http.ResponseWriter, r *http.Request) {
	var in FilterInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := a.store.CreateFilter(r.Context(), in)
	reply(w, http.StatusCreated, f, err)
}

// PATCH /api/filters/{id} {"name","jql","author"} — по токену только свой фильтр.
func (a *app) apiFilterUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "фильтра")
	if err != nil {
		writeErr(w, err)
		return
	}
	var in FilterInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	f, err := a.store.UpdateFilter(r.Context(), id, in, authOf(r) != viaBearer)
	reply(w, http.StatusOK, f, err)
}

// DELETE /api/filters/{id}?author= — по токену только свой фильтр.
func (a *app) apiFilterDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "фильтра")
	if err != nil {
		writeErr(w, err)
		return
	}
	err = a.store.DeleteFilter(r.Context(), id, r.URL.Query().Get("author"), authOf(r) != viaBearer)
	reply(w, http.StatusOK, map[string]any{"deleted": id}, err)
}
