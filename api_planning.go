package main

// REST планирования: релизы (версии проекта).

import (
	"net/http"
	"strconv"
)

func (a *app) routesPlanning(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects/{key}/versions", a.apiVersions)
	mux.HandleFunc("POST /api/projects/{key}/versions", a.apiVersionCreate)
	mux.HandleFunc("GET /api/versions/{id}", a.apiVersionGet)
	mux.HandleFunc("PATCH /api/versions/{id}", a.apiVersionUpdate)
	mux.HandleFunc("DELETE /api/versions/{id}", a.apiVersionDelete)
	mux.HandleFunc("POST /api/versions/{id}/release", a.apiVersionRelease)
	mux.HandleFunc("POST /api/versions/{id}/unrelease", a.apiVersionUnrelease)
}

func numID(r *http.Request, what string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, invalid("номер %s %q", what, r.PathValue("id"))
	}
	return id, nil
}

// GET /api/projects/{key}/versions?released=1 — версии проекта по порядку выпуска.
func (a *app) apiVersions(w http.ResponseWriter, r *http.Request) {
	vs, err := a.store.Versions(r.Context(), r.PathValue("key"), truthy(r.URL.Query().Get("released")))
	reply(w, http.StatusOK, map[string]any{"versions": vs}, err)
}

func (a *app) apiVersionCreate(w http.ResponseWriter, r *http.Request) {
	var in VersionInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.store.CreateVersion(r.Context(), r.PathValue("key"), in)
	reply(w, http.StatusCreated, v, err)
}

// GET /api/versions/{id} — версия, прогресс и её задачи (вместе с закрытыми).
func (a *app) apiVersionGet(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "версии")
	if err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.store.Version(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	tasks, err := a.store.VersionTasks(r.Context(), id)
	reply(w, http.StatusOK, map[string]any{"version": v, "tasks": tasks}, err)
}

func (a *app) apiVersionUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "версии")
	if err != nil {
		writeErr(w, err)
		return
	}
	var in VersionInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.store.UpdateVersion(r.Context(), id, in)
	reply(w, http.StatusOK, v, err)
}

// DELETE /api/versions/{id}?confirm=N&author= — с задачами только при N, равном их числу.
func (a *app) apiVersionDelete(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "версии")
	if err != nil {
		writeErr(w, err)
		return
	}
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("confirm"))
	err = a.store.DeleteVersion(r.Context(), id, n, q.Get("author"))
	reply(w, http.StatusOK, map[string]any{"deleted": id}, err)
}

// POST /api/versions/{id}/release {"move_to": "next"|"none"|id|имя, "release_date", "author"}.
// Незакрытые задачи без move_to — 409 со списком tasks.
func (a *app) apiVersionRelease(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "версии")
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		MoveTo      any    `json:"move_to"`
		ReleaseDate string `json:"release_date"`
		Author      string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	ri := ReleaseInput{ReleaseDate: in.ReleaseDate, Author: in.Author}
	switch v := in.MoveTo.(type) {
	case nil:
	case string:
		ri.MoveTo = v
	case float64:
		ri.MoveTo = strconv.FormatInt(int64(v), 10)
	default:
		writeErr(w, invalid("move_to: номер или имя версии, next или none"))
		return
	}
	res, err := a.store.ReleaseVersion(r.Context(), id, ri)
	reply(w, http.StatusOK, res, err)
}

func (a *app) apiVersionUnrelease(w http.ResponseWriter, r *http.Request) {
	id, err := numID(r, "версии")
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Author string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.store.UnreleaseVersion(r.Context(), id, in.Author)
	reply(w, http.StatusOK, v, err)
}
