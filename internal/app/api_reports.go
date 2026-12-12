package app

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Отчёты, только чтение:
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

// GET /api/dashboard?assignee= — сводка: пусто — владелец.
func (a *app) apiDashboard(w http.ResponseWriter, r *http.Request) {
	d, err := DashboardOf(r.Context(), a.store, r.URL.Query().Get("assignee"))
	reply(w, r, http.StatusOK, d, err)
}

// intParam — необязательное целое из запроса; мусор — отказ, а не тихий ноль.
func intParam(v, name string) (int, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, i18n.Invalid("err.api.nonneg_int", name, v)
	}
	return n, nil
}

// reportSprint — спринт отчёта: номер, имя или active (пусто — тоже идущий
// спринт доски).
func reportSprint(ctx context.Context, s *store.Store, ref string) (*store.Sprint, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "active"
	}
	id, err := s.SprintRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (a *app) apiReportBurndown(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sp, err := reportSprint(r.Context(), a.store, q.Get("sprint"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	days, err := a.store.Burndown(r.Context(), sp.ID)
	reply(w, r, http.StatusOK, map[string]any{"sprint": sp, "burndown": days}, err)
}

func (a *app) apiReportVelocity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, err := intParam(q.Get("n"), "n")
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := VelocityOf(r.Context(), a.store, n)
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiReportFlow(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, err := intParam(q.Get("days"), "days")
	if err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := FlowOf(r.Context(), a.store, q.Get("project"), days, q.Get("unit"))
	reply(w, r, http.StatusOK, f, err)
}

func (a *app) apiReportReleases(w http.ResponseWriter, r *http.Request) {
	rs, err := ReleaseReport(r.Context(), a.store, r.URL.Query().Get("project"))
	reply(w, r, http.StatusOK, rs, err)
}

// GET /api/status?project=&label= — сводка экрана статуса (status.go).
func (a *app) apiStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rep, err := Status(r.Context(), a.store, q.Get("project"), q.Get("label"))
	reply(w, r, http.StatusOK, rep, err)
}
