package web

import (
	"log"
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// REST запуска агентов для человека (docs/agent-launch.md). Запускает, останавливает и настраивает только вошедший в
// браузере: сервис узнаёт его по номеру живого входа, которого у запроса с токеном нет.
func (a *app) routesRuns(mux *router) {
	mux.api("GET /issues/{id}/runs", a.apiRuns)
	mux.api("POST /issues/{id}/launch", a.apiLaunch)
	mux.api("POST /issues/{id}/runs/{run}/stop", a.apiRunStop)
	mux.api("POST /issues/{id}/runs/{run}/retry", a.apiRunRetry)
	mux.api("GET /projects/{key}/launch", a.apiLaunchSettings)
	mux.api("PUT /projects/{key}/launch", a.apiLaunchSettingsPut)
	mux.api("POST /projects/{key}/runners", a.apiRunnerCreate)
	mux.api("PUT /projects/{key}/runners/{id}", a.apiRunnerProject)
	mux.api("DELETE /runners/{id}", a.apiRunnerRevoke)
	mux.api("PUT /launch/people/{id}", a.apiLauncher)
}

func pathInt(r *http.Request, name string) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || n <= 0 {
		return 0, i18n.Invalid("err.runs.number", r.PathValue(name))
	}
	return n, nil
}

func (a *app) apiRuns(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	var out *service.IssueRunsDTO
	if err == nil {
		out, err = a.svc.Runs().ForTask(r.Context(), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

// POST /api/v1/issues/{id}/launch {"agent"} или {"role"}
func (a *app) apiLaunch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Agent string `json:"agent"`
		Role  string `json:"role"`
	}
	id, err := a.pathID(r)
	if err == nil {
		err = readJSON(r, &in)
	}
	var out *service.RunDTO
	if err == nil {
		out, err = a.svc.Runs().Launch(r.Context(), id, in.Agent, in.Role)
	}
	reply(w, r, http.StatusCreated, out, err)
}

// issueRun — номера карточки и запуска из пути.
func (a *app) issueRun(r *http.Request) (id, run int64, err error) {
	if id, err = a.pathID(r); err == nil {
		run, err = pathInt(r, "run")
	}
	return id, run, err
}

func (a *app) apiRunStop(w http.ResponseWriter, r *http.Request) {
	id, run, err := a.issueRun(r)
	if err == nil {
		err = a.svc.Runs().Stop(r.Context(), id, run)
	}
	reply(w, r, http.StatusOK, okReply, err)
}

func (a *app) apiRunRetry(w http.ResponseWriter, r *http.Request) {
	id, run, err := a.issueRun(r)
	var out *service.RunDTO
	if err == nil {
		out, err = a.svc.Runs().Retry(r.Context(), id, run)
	}
	reply(w, r, http.StatusCreated, out, err)
}

// launchAssigned — правка одной карточки сменила исполнителя. Правка уже записана: сбой запуска её не отменяет, а
// запустить можно кнопкой.
func (a *app) launchAssigned(r *http.Request, before, after *store.Task) {
	if before == nil || after == nil || before.Assignee == after.Assignee {
		return
	}
	if err := a.svc.Runs().Assigned(r.Context(), after.ID, after.Assignee); err != nil && !i18n.Abandoned(r.Context(), err) {
		log.Printf("запуск агента по назначению #%d: %v", after.ID, err)
	}
}

func (a *app) apiLaunchSettings(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.svc.Runs().Settings(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, out, err)
}

// PUT /api/v1/projects/{key}/launch {"enabled", "limit"}
func (a *app) apiLaunchSettingsPut(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
		Limit   int  `json:"limit"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	out, err := a.svc.Runs().SetSettings(r.Context(), r.PathValue("key"), in.Enabled, in.Limit)
	reply(w, r, http.StatusOK, out, err)
}

// POST /api/v1/projects/{key}/runners {"name"} — токен виден только в этом ответе.
func (a *app) apiRunnerCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	out, err := a.svc.Runs().CreateRunner(r.Context(), r.PathValue("key"), in.Name)
	reply(w, r, http.StatusCreated, out, err)
}

// PUT /api/v1/projects/{key}/runners/{id} {"on"} — добавить программу в проект или убрать.
func (a *app) apiRunnerProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On bool `json:"on"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	id, err := pathInt(r, "id")
	if err == nil {
		err = a.svc.Runs().SetRunnerProject(r.Context(), r.PathValue("key"), id, in.On)
	}
	reply(w, r, http.StatusOK, okReply, err)
}

// PUT /api/v1/launch/people/{id} {"on"} — владелец разрешает администратору запускать агентов.
func (a *app) apiLauncher(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On bool `json:"on"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	id, err := pathInt(r, "id")
	if err == nil {
		err = a.svc.Runs().SetLauncher(r.Context(), id, in.On)
	}
	reply(w, r, http.StatusOK, okReply, err)
}

func (a *app) apiRunnerRevoke(w http.ResponseWriter, r *http.Request) {
	err := cookieAdmin(r)
	var id int64
	if err == nil {
		id, err = pathInt(r, "id")
	}
	if err == nil {
		err = a.svc.Runs().RevokeRunner(r.Context(), id)
	}
	reply(w, r, http.StatusOK, okReply, err)
}
