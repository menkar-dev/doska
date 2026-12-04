package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
)

// Отчёты (Э2.3), только чтение:
//
//	GET /api/reports/burndown?sprint=&project= — номер, имя или active (пусто — идущий)
//	GET /api/reports/velocity?project=&n=
//	GET /api/reports/flow?project=&days=&unit=tasks|points
//	GET /api/reports/releases?project=
func (a *app) routesReports(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/reports/burndown", a.apiReportBurndown)
	mux.HandleFunc("GET /api/reports/velocity", a.apiReportVelocity)
	mux.HandleFunc("GET /api/reports/flow", a.apiReportFlow)
	mux.HandleFunc("GET /api/reports/releases", a.apiReportReleases)
	mux.HandleFunc("GET /api/dashboard", a.apiDashboard)
	mux.HandleFunc("GET /api/status", a.apiStatus)
}

// GET /api/dashboard?assignee= — сводка (Э2.4): пусто — владелец.
func (a *app) apiDashboard(w http.ResponseWriter, r *http.Request) {
	d, err := a.store.Dashboard(r.Context(), r.URL.Query().Get("assignee"))
	reply(w, http.StatusOK, d, err)
}

// intParam — необязательное целое из запроса; мусор — отказ, а не тихий ноль.
func intParam(v, name string) (int, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, invalid("%s=%q: a non-negative integer is required", name, v)
	}
	return n, nil
}

// reportSprint — спринт отчёта: номер, имя или active (пусто — тоже идущий
// спринт доски).
func (s *Store) reportSprint(ctx context.Context, ref string) (*Sprint, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "active"
	}
	id, err := s.sprintRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (a *app) apiReportBurndown(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sp, err := a.store.reportSprint(r.Context(), q.Get("sprint"))
	if err != nil {
		writeErr(w, err)
		return
	}
	days, err := a.store.Burndown(r.Context(), sp.ID)
	reply(w, http.StatusOK, map[string]any{"sprint": sp, "burndown": days}, err)
}

func (a *app) apiReportVelocity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, err := intParam(q.Get("n"), "n")
	if err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.store.Velocity(r.Context(), n)
	reply(w, http.StatusOK, v, err)
}

func (a *app) apiReportFlow(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, err := intParam(q.Get("days"), "days")
	if err != nil {
		writeErr(w, err)
		return
	}
	f, err := a.store.Flow(r.Context(), q.Get("project"), days, q.Get("unit"))
	reply(w, http.StatusOK, f, err)
}

func (a *app) apiReportReleases(w http.ResponseWriter, r *http.Request) {
	rs, err := a.store.ReleaseReport(r.Context(), r.URL.Query().Get("project"))
	reply(w, http.StatusOK, rs, err)
}

// GET /api/status?project=&label= — сводка экрана статуса (status.go).
func (a *app) apiStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rep, err := a.store.Status(r.Context(), q.Get("project"), q.Get("label"))
	reply(w, http.StatusOK, rep, err)
}
