package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
)

func (a *app) routesReports(mux *router) {
	mux.api("GET /reports/burndown", a.apiReportBurndown)
	mux.api("GET /reports/velocity", a.apiReportVelocity)
	mux.api("GET /reports/flow", a.apiReportFlow)
	mux.api("GET /reports/releases", a.apiReportReleases)
	mux.api("GET /dashboard", a.apiDashboard)
	mux.api("GET /status", a.apiStatus)
}

// without assignee it is owner
func (a *app) apiDashboard(w http.ResponseWriter, r *http.Request) {
	d, err := a.svc.Reports().Dashboard(r.Context(), r.URL.Query().Get("assignee"))
	reply(w, r, http.StatusOK, d, err)
}

// Garbage is refused rather than read as zero.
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

func (a *app) apiReportBurndown(w http.ResponseWriter, r *http.Request) {
	rep, err := a.svc.Reports().Burndown(r.Context(), r.URL.Query().Get("sprint"))
	reply(w, r, http.StatusOK, rep, err)
}

func (a *app) apiReportVelocity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, err := intParam(q.Get("n"), "n")
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Reports().Velocity(r.Context(), n)
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiReportFlow(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, err := intParam(q.Get("days"), "days")
	if err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.svc.Reports().Flow(r.Context(), q.Get("project"), days, q.Get("unit"))
	reply(w, r, http.StatusOK, f, err)
}

func (a *app) apiReportReleases(w http.ResponseWriter, r *http.Request) {
	rs, err := a.svc.Reports().Releases(r.Context(), r.URL.Query().Get("project"))
	reply(w, r, http.StatusOK, rs, err)
}

func (a *app) apiStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rep, err := a.svc.Reports().Status(r.Context(), q.Get("project"), q.Get("label"))
	reply(w, r, http.StatusOK, rep, err)
}
