package app

// REST планирования: релизы (версии проекта), спринты и учёт времени.

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func (a *app) routesPlanning(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{key}/versions", a.apiVersions)
	mux.HandleFunc("POST /api/projects/{key}/versions", a.apiVersionCreate)
	mux.HandleFunc("GET /api/versions/{id}", a.apiVersionGet)
	mux.HandleFunc("PATCH /api/versions/{id}", a.apiVersionUpdate)
	mux.HandleFunc("DELETE /api/versions/{id}", a.apiVersionDelete)
	mux.HandleFunc("POST /api/versions/{id}/release", a.apiVersionRelease)
	mux.HandleFunc("POST /api/versions/{id}/unrelease", a.apiVersionUnrelease)

	mux.HandleFunc("GET /api/sprints", a.apiSprints)
	mux.HandleFunc("POST /api/sprints", a.apiSprintCreate)
	mux.HandleFunc("GET /api/sprints/{id}", a.apiSprintGet)
	mux.HandleFunc("PATCH /api/sprints/{id}", a.apiSprintUpdate)
	mux.HandleFunc("DELETE /api/sprints/{id}", a.apiSprintDelete)
	mux.HandleFunc("POST /api/sprints/{id}/start", a.apiSprintStart)
	mux.HandleFunc("POST /api/sprints/{id}/complete", a.apiSprintComplete)
	mux.HandleFunc("POST /api/sprints/{id}/plan", a.apiSprintPlan)

	mux.HandleFunc("GET /api/tasks/{id}/worklog", a.apiWorklogs)
	mux.HandleFunc("POST /api/tasks/{id}/worklog", a.apiLogWork)
	mux.HandleFunc("DELETE /api/worklog/{id}", a.apiWorklogDelete)
}

func (a *app) apiWorklogs(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ws, err := a.store.Worklogs(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"worklog": ws}, err)
}

// POST /api/tasks/{id}/worklog {"time":"1h 30m" | "hours":1.5, "day", "comment", "remaining_hours", "author"}.
func (a *app) apiLogWork(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in store.LogWorkInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	wl, err := a.store.LogWork(r.Context(), id, in)
	reply(w, r, http.StatusCreated, wl, err)
}

// DELETE /api/worklog/{id}?author= — запись удаляется, её время возвращается в остаток.
func (a *app) apiWorklogDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.entry"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// По токену — только свои записи; владелец в интерфейсе (cookie) — любые.
	err = a.store.DeleteWorklog(r.Context(), id, r.URL.Query().Get("author"), canAnyAuthor(r))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// GET /api/sprints?closed=1 — спринты доски: идущий, запланированные, (закрытые).
func (a *app) apiSprints(w http.ResponseWriter, r *http.Request) {
	ss, err := a.store.Sprints(r.Context(), truthy(r.URL.Query().Get("closed")))
	reply(w, r, http.StatusOK, map[string]any{"sprints": ss}, err)
}

func (a *app) apiSprintCreate(w http.ResponseWriter, r *http.Request) {
	var in store.SprintInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.store.CreateSprint(r.Context(), in)
	reply(w, r, http.StatusCreated, sp, err)
}

// GET /api/sprints/{id} — спринт, его задачи и burndown по дням.
func (a *app) apiSprintGet(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.store.Sprint(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tasks, err := a.store.SprintTasks(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	burn, err := a.store.Burndown(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"sprint": sp, "tasks": tasks, "burndown": burn}, err)
}

func (a *app) apiSprintUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in store.SprintInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.store.UpdateSprint(r.Context(), id, in)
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
	err = a.store.DeleteSprint(r.Context(), id, n, q.Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// POST /api/sprints/{id}/start {"goal","start_date","end_date","capacity","author"}.
func (a *app) apiSprintStart(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in store.SprintInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	sp, err := a.store.StartSprint(r.Context(), id, in)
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
		MoveTo    any                `json:"move_to"`
		Author    string             `json:"author"`
		NewSprint *store.SprintInput `json:"new_sprint"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	ci := store.CompleteInput{Author: in.Author, NewSprint: in.NewSprint}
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
	res, err := a.store.CompleteSprint(r.Context(), id, ci)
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
	vs, err := a.store.Versions(r.Context(), r.PathValue("key"), truthy(r.URL.Query().Get("released")))
	reply(w, r, http.StatusOK, map[string]any{"versions": vs}, err)
}

func (a *app) apiVersionCreate(w http.ResponseWriter, r *http.Request) {
	var in store.VersionInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.store.CreateVersion(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusCreated, v, err)
}

// GET /api/versions/{id} — версия, прогресс и её задачи (вместе с закрытыми).
func (a *app) apiVersionGet(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.store.Version(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tasks, err := a.store.VersionTasks(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"version": v, "tasks": tasks}, err)
}

func (a *app) apiVersionUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, i18n.Key("err.w.version"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in store.VersionInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.store.UpdateVersion(r.Context(), id, in)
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
	err = a.store.DeleteVersion(r.Context(), id, n, q.Get("author"))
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
	ri := store.ReleaseInput{ReleaseDate: in.ReleaseDate, Author: in.Author}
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
	res, err := a.store.ReleaseVersion(r.Context(), id, ri)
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
	v, err := a.store.UnreleaseVersion(r.Context(), id, in.Author)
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
		store.PlanInput
		Add    []any `json:"add"`
		Remove []any `json:"remove"`
	}
	if err := readJSONMax(r, &req, 64<<10); err != nil {
		writeErr(w, r, err)
		return
	}
	in := req.PlanInput
	if len(req.Add)+len(req.Remove) > store.BulkMax {
		writeErr(w, r, i18n.Invalid("err.bulk.too_many", len(req.Add)+len(req.Remove), store.BulkMax))
		return
	}
	for _, v := range req.Add {
		tid, err := a.store.ResolveAny(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		in.Add = append(in.Add, tid)
	}
	for _, v := range req.Remove {
		tid, err := a.store.ResolveAny(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		in.Remove = append(in.Remove, tid)
	}
	res, err := a.store.Plan(r.Context(), id, in)
	reply(w, r, http.StatusOK, res, err)
}
