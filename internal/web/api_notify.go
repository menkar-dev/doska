package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/store"
)

// Наблюдатели и уведомления по REST:
//
//	GET  /api/notifications?who=&unread=1&limit=  — уведомления (пусто — владелец) и сколько непрочитанных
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
	var more bool
	var last int64
	total := 0
	ns, unread, err := a.store.Notifications(r.Context(), store.NotifyFilter{Who: q.Get("who"), UnreadOnly: truthy(q.Get("unread")),
		Limit: pr.Limit, Page: true, After: after, Asc: !pr.Desc(), More: &more, LastID: &last, Total: &total})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var tp *int
	if total >= 0 {
		tp = &total
	}
	writeJSON(w, http.StatusOK, struct {
		pageOf
		Unread int `json:"unread"`
	}{pr.EnvelopeTotal(ns, more, tp, last), unread})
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
	n, err := a.store.MarkRead(r.Context(), req.Author, req.IDs, req.All)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	unread, err := a.store.Unread(r.Context(), req.Author)
	reply(w, r, http.StatusOK, map[string]any{"marked": n, "unread": unread}, err)
}

func (a *app) apiWatchers(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	listPage(w, r, watcherSorts(), func(x store.Watcher) string { return x.Who },
		func() ([]store.Watcher, error) { return a.store.Watchers(r.Context(), id) }, nil)
}

func watcherSorts() *sortSet[store.Watcher] {
	return newSorts[store.Watcher]("order", nil).
		add("who", func(x store.Watcher) []string { return []string{ks(x.Who)} }).
		add("-who", func(x store.Watcher) []string { return []string{ksd(x.Who)} }).
		add("since", func(x store.Watcher) []string { return []string{x.Since} })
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
	ws, err := a.store.Watch(r.Context(), id, req.Author, on)
	reply(w, r, http.StatusOK, map[string]any{"watchers": ws}, err)
}
