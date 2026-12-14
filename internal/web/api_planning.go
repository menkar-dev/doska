package web

// REST планирования: релизы (версии проекта), спринты и учёт времени.

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func (a *app) routesPlanning(mux *router) {
	mux.api("GET /projects/{key}/versions", a.apiVersions)
	mux.api("POST /projects/{key}/versions", a.apiVersionCreate)
	mux.api("GET /versions/{id}", a.apiVersionGet)
	mux.api("PATCH /versions/{id}", a.apiVersionUpdate)
	mux.api("DELETE /versions/{id}", a.apiVersionDelete)
	mux.api("POST /versions/{id}/release", a.apiVersionRelease)
	mux.api("POST /versions/{id}/unrelease", a.apiVersionUnrelease)

	mux.api("GET /sprints", a.apiSprints)
	mux.api("POST /sprints", a.apiSprintCreate)
	mux.api("GET /sprints/{id}", a.apiSprintGet)
	mux.api("PATCH /sprints/{id}", a.apiSprintUpdate)
	mux.api("DELETE /sprints/{id}", a.apiSprintDelete)
	mux.api("POST /sprints/{id}/start", a.apiSprintStart)
	mux.api("POST /sprints/{id}/complete", a.apiSprintComplete)
	mux.api("POST /sprints/{id}/plan", a.apiSprintPlan)

	mux.api("GET /issues/{id}/worklog", a.apiWorklogs)
	mux.api("POST /issues/{id}/worklog", a.apiLogWork)
	mux.api("DELETE /worklog/{id}", a.apiWorklogDelete)
}

func (a *app) apiWorklogs(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ss := newSorts[*service.WorklogDTO]("order", nil).
		add("created", func(x *service.WorklogDTO) []string { return []string{x.CreatedAt} }).
		add("-created", func(x *service.WorklogDTO) []string { return []string{ksd(x.CreatedAt)} }).
		add("day", func(x *service.WorklogDTO) []string { return []string{x.Day} }).
		add("-day", func(x *service.WorklogDTO) []string { return []string{ksd(x.Day)} })
	listPage(w, r, ss, func(x *service.WorklogDTO) string { return itoa(x.ID) },
		func() ([]*service.WorklogDTO, error) { return a.svc.Worklogs().List(r.Context(), id) }, nil)
}

// POST /api/v1/issues/{id}/worklog {"time":"1h 30m" | "hours":1.5, "day", "comment", "remaining_hours", "author"}.
func (a *app) apiLogWork(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.LogWorkInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	wl, err := a.svc.Worklogs().Log(r.Context(), id, in)
	reply(w, r, http.StatusCreated, wl, err)
}

// DELETE /api/worklog/{id}?author= — запись удаляется, её время возвращается в остаток.
func (a *app) apiWorklogDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.entry"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// По токену — только свои записи; администратор в интерфейсе (cookie) — любые (Actor.CanAnyAuthor).
	err = a.svc.Worklogs().Delete(r.Context(), id, r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// GET /api/sprints?closed=1 — спринты доски: идущий, запланированные, (закрытые).
func (a *app) apiSprints(w http.ResponseWriter, r *http.Request) {
	ss := newSorts[*service.SprintDTO]("order", nil).
		add("name", func(x *service.SprintDTO) []string { return []string{ks(x.Name)} }).
		add("-name", func(x *service.SprintDTO) []string { return []string{ksd(ks(x.Name))} }).
		add("start", func(x *service.SprintDTO) []string { return []string{kz(x.StartDate)} }).
		add("-start", func(x *service.SprintDTO) []string { return []string{ksd(x.StartDate)} }).
		add("id", func(x *service.SprintDTO) []string { return nil })
	listPage(w, r, ss, func(x *service.SprintDTO) string { return itoa(x.ID) },
		func() ([]*service.SprintDTO, error) {
			return a.svc.Sprints().List(r.Context(), truthy(r.URL.Query().Get("closed")))
		}, nil)
}

func (a *app) apiSprintCreate(w http.ResponseWriter, r *http.Request) {
	var in service.SprintInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.svc.Sprints().Create(r.Context(), in)
	reply(w, r, http.StatusCreated, sp, err)
}

// GET /api/sprints/{id} — спринт, его задачи и burndown по дням.
func (a *app) apiSprintGet(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.svc.Sprints().Get(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tasks, err := a.svc.Sprints().Tasks(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	burn, err := a.svc.Sprints().Burndown(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"sprint": sp, "tasks": service.NewTaskDTOs(tasks), "burndown": burn}, err)
}

func (a *app) apiSprintUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.SprintInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.svc.Sprints().Update(r.Context(), id, in)
	reply(w, r, http.StatusOK, sp, err)
}

// DELETE /api/sprints/{id}?confirm=N&author= — только запланированный; задачи уходят в бэклог.
func (a *app) apiSprintDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("confirm"))
	err = a.svc.Sprints().Delete(r.Context(), id, n, q.Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// POST /api/sprints/{id}/start {"goal","start_date","end_date","capacity","author"}.
func (a *app) apiSprintStart(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.SprintInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.svc.Sprints().Start(r.Context(), id, in)
	reply(w, r, http.StatusOK, sp, err)
}

// POST /api/sprints/{id}/complete {"move_to": "next"|"new"|"backlog"|id|имя, "author"}.
// Незакрытые без move_to — 409 со списком tasks.
func (a *app) apiSprintComplete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		MoveTo    any                     `json:"move_to"`
		Author    string                  `json:"author"`
		NewSprint *service.SprintInputDTO `json:"new_sprint"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	ci := service.CompleteInputDTO{Author: in.Author, NewSprint: in.NewSprint}
	switch v := in.MoveTo.(type) {
	case nil:
	case string:
		ci.MoveTo = v
	case float64:
		ci.MoveTo = strconv.FormatInt(int64(v), 10)
	default:
		writeErr(w, r, i18n.Invalid("err.plan.move_to_sprint"))
		return
	}
	res, err := a.svc.Sprints().Complete(r.Context(), id, ci)
	reply(w, r, http.StatusOK, res, err)
}

func numID(r *http.Request, what i18n.K) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, i18n.Invalid("err.api.bad_id", what, r.PathValue("id"))
	}
	return id, nil
}

// GET /api/projects/{key}/versions?released=1 — версии проекта по порядку выпуска.
func (a *app) apiVersions(w http.ResponseWriter, r *http.Request) {
	ss := newSorts[*service.VersionDTO]("order", nil).
		add("name", func(x *service.VersionDTO) []string { return []string{ks(x.Name)} }).
		add("-name", func(x *service.VersionDTO) []string { return []string{ksd(ks(x.Name))} }).
		add("release", func(x *service.VersionDTO) []string { return []string{kz(x.ReleaseDate)} }).
		add("-release", func(x *service.VersionDTO) []string { return []string{ksd(x.ReleaseDate)} }).
		add("id", func(x *service.VersionDTO) []string { return nil })
	listPage(w, r, ss, func(x *service.VersionDTO) string { return itoa(x.ID) },
		func() ([]*service.VersionDTO, error) {
			return a.svc.Versions().List(r.Context(), r.PathValue("key"), truthy(r.URL.Query().Get("released")))
		}, nil)
}

func (a *app) apiVersionCreate(w http.ResponseWriter, r *http.Request) {
	var in service.VersionInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Versions().Create(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusCreated, v, err)
}

// GET /api/versions/{id} — версия, прогресс и её задачи (вместе с закрытыми).
func (a *app) apiVersionGet(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Versions().Get(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tasks, err := a.svc.Versions().Tasks(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"version": v, "tasks": service.NewTaskDTOs(tasks)}, err)
}

func (a *app) apiVersionUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.VersionInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Versions().Update(r.Context(), id, in)
	reply(w, r, http.StatusOK, v, err)
}

// DELETE /api/versions/{id}?confirm=N&author= — с задачами только при N, равном их числу.
func (a *app) apiVersionDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("confirm"))
	err = a.svc.Versions().Delete(r.Context(), id, n, q.Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// POST /api/versions/{id}/release {"move_to": "next"|"none"|id|имя, "release_date", "author"}.
// Незакрытые задачи без move_to — 409 со списком tasks.
func (a *app) apiVersionRelease(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		MoveTo      any    `json:"move_to"`
		ReleaseDate string `json:"release_date"`
		Author      string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	ri := service.ReleaseInputDTO{ReleaseDate: in.ReleaseDate, Author: in.Author}
	switch v := in.MoveTo.(type) {
	case nil:
	case string:
		ri.MoveTo = v
	case float64:
		ri.MoveTo = strconv.FormatInt(int64(v), 10)
	default:
		writeErr(w, r, i18n.Invalid("err.plan.move_to_version"))
		return
	}
	res, err := a.svc.Versions().Release(r.Context(), id, ri)
	reply(w, r, http.StatusOK, res, err)
}

func (a *app) apiVersionUnrelease(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Author string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Versions().Unrelease(r.Context(), id, in.Author)
	reply(w, r, http.StatusOK, v, err)
}

// POST /api/sprints/{id}/plan {"add":[ids|ключи], "remove":[…], "dry_run":bool,
// "if_updated_at":{"12":"…"}, "author"}. Всё или ничего; пробный прогон ничего не
// пишет.
func (a *app) apiSprintPlan(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var req struct {
		service.PlanInputDTO
		Add    []any `json:"add"`
		Remove []any `json:"remove"`
	}
	if err := readJSONMax(r, &req, 64<<10); err != nil {
		writeErr(w, r, err)
		return
	}
	in := req.PlanInputDTO
	if len(req.Add)+len(req.Remove) > store.BulkMax {
		writeErr(w, r, i18n.Invalid("err.bulk.too_many", len(req.Add)+len(req.Remove), store.BulkMax))
		return
	}
	for _, v := range req.Add {
		tid, err := a.svc.Ref(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		in.Add = append(in.Add, tid)
	}
	for _, v := range req.Remove {
		tid, err := a.svc.Ref(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		in.Remove = append(in.Remove, tid)
	}
	res, err := a.svc.Sprints().Plan(r.Context(), id, in)
	reply(w, r, http.StatusOK, res, err)
}
