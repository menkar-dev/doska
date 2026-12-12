package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// REST поиска и сохранённых фильтров.
func (a *app) routesSearch(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/search", a.apiSearch)
	mux.HandleFunc("GET /api/jql/suggest", a.apiJQLSuggest)
	mux.HandleFunc("POST /api/command", a.apiCommand)
	mux.HandleFunc("GET /api/command/suggest", a.apiCommandSuggest)
	mux.HandleFunc("GET /api/filters", a.apiFilters)
	mux.HandleFunc("POST /api/filters", a.apiFilterCreate)
	mux.HandleFunc("GET /api/filters/{id}", a.apiFilterGet)
	mux.HandleFunc("PATCH /api/filters/{id}", a.apiFilterUpdate)
	mux.HandleFunc("DELETE /api/filters/{id}", a.apiFilterDelete)
}

// GET /api/search?jql=…|filter=имя&limit=&archived_projects=1&fields=&max_text=
func (a *app) apiSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := a.store.Search(r.Context(), store.SearchInput{JQL: q.Get("jql"), Filter: q.Get("filter"),
		ArchivedProjects: truthy(q.Get("archived_projects")), Limit: limit})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	o, err := view.ReadOptsFromQuery(q)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if !o.Any() {
		reply(w, r, http.StatusOK, res, nil)
		return
	}
	proj, err := view.ReadTasks(res.Tasks, o)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := view.ToMap(res)
	if err == nil {
		out["tasks"] = proj
	}
	reply(w, r, http.StatusOK, out, err)
}

func (a *app) apiFilters(w http.ResponseWriter, r *http.Request) {
	fs, err := a.store.Filters(r.Context())
	out := map[string]any{"filters": fs}
	if err == nil && truthy(r.URL.Query().Get("counts")) { // ?counts=1 — сколько задач у каждого
		out["counts"] = a.store.FilterCounts(r.Context(), fs, truthy(r.URL.Query().Get("archived_projects")))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (a *app) apiFilterGet(w http.ResponseWriter, r *http.Request) {
	f, err := a.store.FilterByRef(r.Context(), r.PathValue("id"))
	reply(w, r, http.StatusOK, f, err)
}

// POST /api/filters {"name","jql","author"}
func (a *app) apiFilterCreate(w http.ResponseWriter, r *http.Request) {
	var in store.FilterInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.store.CreateFilter(r.Context(), in)
	reply(w, r, http.StatusCreated, f, err)
}

// PATCH /api/filters/{id} {"name","jql","author"} — по токену только свой фильтр.
func (a *app) apiFilterUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.filter"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in store.FilterInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.store.UpdateFilter(r.Context(), id, in, canAnyAuthor(r))
	reply(w, r, http.StatusOK, f, err)
}

// DELETE /api/filters/{id}?author= — по токену только свой фильтр.
func (a *app) apiFilterDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.filter"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.store.DeleteFilter(r.Context(), id, r.URL.Query().Get("author"), canAnyAuthor(r))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// GET /api/jql/suggest?q=&pos= — подсказки к запросу на позиции курсора (jql_suggest.go).
// pos — в символах, с нуля; без него курсор в конце запроса.
func (a *app) apiJQLSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pos := -1
	if v := q.Get("pos"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, r, i18n.Invalid("err.api.pos", v))
			return
		}
		pos = n
	}
	res, err := jql.JQLSuggest(r.Context(), a.store, q.Get("q"), pos)
	res.Localize(apiLang(r))
	reply(w, r, http.StatusOK, res, err)
}

// POST /api/command {"ids":[1,"TSK-2"], "command":"sprint next state in progress", "comment":"",
// "author":"…", "dry_run":true, "create_labels":false} — команда §4.4 через пакетную правку
// (command.go → BulkEdit): её правила, всё или ничего, пробный прогон без записи. Ответ — как у
// /api/tasks/bulk плюс steps (разбор). Ошибка разбора — 400 с offset, length и expected.
func (a *app) apiCommand(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs          []any  `json:"ids"`
		Command      string `json:"command"`
		Comment      string `json:"comment"`
		Author       string `json:"author"`
		DryRun       bool   `json:"dry_run"`
		CreateLabels bool   `json:"create_labels"`
		AckWarnings  bool   `json:"ack_warnings"`
	}
	if err := readJSONMax(r, &req, 64<<10); err != nil {
		writeErr(w, r, err)
		return
	}
	if len(req.IDs) > store.BulkMax {
		writeErr(w, r, i18n.Invalid("err.bulk.too_many", len(req.IDs), store.BulkMax))
		return
	}
	in := jql.CommandInput{Command: req.Command, Comment: req.Comment, Author: req.Author, DryRun: req.DryRun, CreateLabels: req.CreateLabels, AckWarnings: req.AckWarnings}
	for _, v := range req.IDs {
		id, err := a.store.ResolveAny(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		in.IDs = append(in.IDs, id)
	}
	out, err := jql.ApplyCommand(r.Context(), a.store, in)
	reply(w, r, http.StatusOK, out, err)
}

// GET /api/command/suggest?q=&pos= — подсказка команды на позиции курсора (command_suggest.go),
// форма ответа та же, что у /api/jql/suggest.
func (a *app) apiCommandSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pos := -1
	if v := q.Get("pos"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeErr(w, r, i18n.Invalid("err.api.pos", v))
			return
		}
		pos = n
	}
	res, err := jql.CommandSuggest(r.Context(), a.store, q.Get("q"), pos)
	res.Localize(apiLang(r))
	reply(w, r, http.StatusOK, res, err)
}
