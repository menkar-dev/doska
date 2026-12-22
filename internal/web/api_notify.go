package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/service"
)

// Наблюдатели и уведомления по REST:
//
//	GET  /api/notifications?who=&unread=1&limit=  — уведомления (пусто — владелец, по личному токену — только свои) и сколько непрочитанных
//	POST /api/notifications/read                  — {"author", "ids": [..]} или {"author", "all": true}; только свои
//	GET  /api/v1/issues/{id}/watchers                 — кто следит
//	POST /api/v1/issues/{id}/watch                    — {"author", "watch": true|false}; подписывают только себя
func (a *app) routesNotify(mux *router) {
	mux.api("GET /notifications", a.apiNotifications)
	mux.api("POST /notifications/read", a.apiNotifyRead)
	mux.api("GET /issues/{id}/watchers", a.apiWatchers)
	mux.api("POST /issues/{id}/watch", a.apiWatch)
}

// apiNotifications — GET /api/v1/notifications?who=&unread=1&limit=&sort=-created|created&cursor=;
// помимо конверта — unread (сколько непрочитанных вообще, не только на странице).
func (a *app) apiNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pr, err := parsePage(q, idPaging, queryKey(r))
	var after int64
	if err == nil {
		after, err = pr.numAfter()
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Notifications().List(r.Context(), service.NotifyFilterDTO{Who: q.Get("who"), UnreadOnly: truthy(q.Get("unread")),
		Limit: pr.Limit, Page: true, After: after, Asc: !pr.Desc(), WithTotal: true})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var tp *int
	if p.Total >= 0 {
		tp = &p.Total
	}
	writeJSON(w, http.StatusOK, struct {
		pageOf
		Unread int `json:"unread"`
	}{pr.EnvelopeTotal(p.Items, p.More, tp, p.LastID), p.Unread})
}

func (a *app) apiNotifyRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Author string  `json:"author"`
		IDs    []int64 `json:"ids"`
		All    bool    `json:"all"`
	}
	if err := readJSONMax(r, &req, 64<<10); err != nil {
		writeErr(w, r, err)
		return
	}
	n, err := a.svc.Notifications().MarkRead(r.Context(), req.Author, req.IDs, req.All)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	unread, err := a.svc.Notifications().Unread(r.Context(), req.Author)
	reply(w, r, http.StatusOK, map[string]any{"marked": n, "unread": unread}, err)
}

func (a *app) apiWatchers(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	listPage(w, r, watcherSorts(), func(x *service.WatcherDTO) string { return x.Who },
		func() ([]*service.WatcherDTO, error) { return a.svc.Notifications().Watchers(r.Context(), id) }, nil)
}

func watcherSorts() *sortSet[*service.WatcherDTO] {
	return newSorts[*service.WatcherDTO]("order", nil).
		add("who", func(x *service.WatcherDTO) []string { return []string{ks(x.Who)} }).
		add("-who", func(x *service.WatcherDTO) []string { return []string{ksd(x.Who)} }).
		add("since", func(x *service.WatcherDTO) []string { return []string{x.Since} })
}

func (a *app) apiWatch(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var req struct {
		Author string `json:"author"`
		Watch  *bool  `json:"watch"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	on := req.Watch == nil || *req.Watch
	ws, err := a.svc.Notifications().Watch(r.Context(), id, req.Author, on)
	reply(w, r, http.StatusOK, map[string]any{"watchers": ws}, err)
}
