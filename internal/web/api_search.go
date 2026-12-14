package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// REST поиска и сохранённых фильтров.
func (a *app) routesSearch(mux *router) {
	mux.api("GET /search", a.apiSearch)
	mux.api("GET /jql/suggest", a.apiJQLSuggest)
	mux.api("POST /command", a.apiCommand)
	mux.api("GET /command/suggest", a.apiCommandSuggest)
	mux.api("GET /filters", a.apiFilters)
	mux.api("POST /filters", a.apiFilterCreate)
	mux.api("GET /filters/{id}", a.apiFilterGet)
	mux.api("PATCH /filters/{id}", a.apiFilterUpdate)
	mux.api("DELETE /filters/{id}", a.apiFilterDelete)
}

// GET /api/v1/search?jql=…|filter=имя&archived_projects=1&limit=&sort=&cursor=&fields=&max_text=
// Помимо конверта — jql (выполненный запрос), filter (если искали по сохранённому) и points
// (SP всех найденных, не только страницы).
func (a *app) apiSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var res *store.SearchResult
	taskPage(w, r, q, true, func() ([]*store.Task, error) {
		saved, err := a.svc.Filters().Resolve(r.Context(), q.Get("filter"))
		if err != nil {
			return nil, err
		}
		res, err = a.store.Search(r.Context(), store.SearchInput{JQL: q.Get("jql"), Filter: saved,
			ArchivedProjects: truthy(q.Get("archived_projects")), All: true})
		if err != nil {
			return nil, err
		}
		return res.Tasks, nil
	}, func(env pageOf, _ []*store.Task) any {
		return struct {
			pageOf
			JQL    string             `json:"jql"`
			Filter *service.FilterDTO `json:"filter,omitempty"`
			Points int                `json:"points"`
		}{env, res.JQL, service.FilterOf(res.Filter), res.Points}
	})
}

func filterSorts() *sortSet[service.FilterDTO] {
	return newSorts[service.FilterDTO]("order", nil).
		add("name", func(f service.FilterDTO) []string { return []string{ks(f.Name)} }).
		add("-name", func(f service.FilterDTO) []string { return []string{ksd(ks(f.Name))} }).
		add("-updated", func(f service.FilterDTO) []string { return []string{ksd(f.UpdatedAt)} }).
		add("id", func(f service.FilterDTO) []string { return nil })
}

// GET /api/v1/filters?counts=1&archived_projects=1 — counts (по умолчанию нет): сколько задач
// находит каждый фильтр страницы, ключ — id фильтра.
func (a *app) apiFilters(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var page []service.FilterDTO
	listPage(w, r, filterSorts(), func(f service.FilterDTO) string { return itoa(f.ID) },
		func() ([]service.FilterDTO, error) { return a.svc.Filters().List(r.Context()) },
		func(env pageOf) any {
			page, _ = env.Items.([]service.FilterDTO)
			if !truthy(q.Get("counts")) {
				return env
			}
			return struct {
				pageOf
				Counts map[int64]int `json:"counts"`
			}{env, a.svc.Filters().Counts(r.Context(), page, truthy(q.Get("archived_projects")))}
		})
}

func (a *app) apiFilterGet(w http.ResponseWriter, r *http.Request) {
	f, err := a.svc.Filters().Get(r.Context(), r.PathValue("id"))
	reply(w, r, http.StatusOK, f, err)
}

// POST /api/filters {"name","jql","author"}
func (a *app) apiFilterCreate(w http.ResponseWriter, r *http.Request) {
	var in service.FilterInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.svc.Filters().Create(r.Context(), in)
	reply(w, r, http.StatusCreated, f, err)
}

// PATCH /api/filters/{id} {"name","jql","author"} — по токену только свой фильтр.
func (a *app) apiFilterUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.filter"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.FilterInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.svc.Filters().Update(r.Context(), id, in)
	reply(w, r, http.StatusOK, f, err)
}

// DELETE /api/filters/{id}?author= — по токену только свой фильтр.
func (a *app) apiFilterDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.filter"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.svc.Filters().Delete(r.Context(), id, r.URL.Query().Get("author"))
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
	res, err := a.svc.Suggest().JQLSuggest(r.Context(), q.Get("q"), pos)
	res.Localize(apiLang(r))
	reply(w, r, http.StatusOK, res, err)
}

// POST /api/command {"ids":[1,"TSK-2"], "command":"sprint next state in progress", "comment":"",
// "author":"…", "dry_run":true, "create_labels":false} — команда §4.4 через пакетную правку
// (command.go → BulkEdit): её правила, всё или ничего, пробный прогон без записи. Ответ — как у
// /api/v1/issues/bulk плюс steps (разбор). Ошибка разбора — 400 с offset, length и expected.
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
		id, err := a.svc.Ref(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		in.IDs = append(in.IDs, id)
	}
	out, err := a.svc.ApplyCommand(r.Context(), in)
	reply(w, r, http.StatusOK, service.NewCommandResultDTO(out), err)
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
	res, err := a.svc.Suggest().CommandSuggest(r.Context(), q.Get("q"), pos)
	res.Localize(apiLang(r))
	reply(w, r, http.StatusOK, res, err)
}
