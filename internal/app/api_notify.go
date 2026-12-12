package app

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/store"
)

// Наблюдатели и уведомления по REST:
//
//	GET  /api/notifications?who=&unread=1&limit=  — уведомления (пусто — владелец) и сколько непрочитанных
//	POST /api/notifications/read                  — {"author", "ids": [..]} или {"author", "all": true}; только свои
//	GET  /api/tasks/{id}/watchers                 — кто следит
//	POST /api/tasks/{id}/watch                    — {"author", "watch": true|false}; подписывают только себя
func (a *app) routesNotify(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notifications", a.apiNotifications)
	mux.HandleFunc("POST /api/notifications/read", a.apiNotifyRead)
	mux.HandleFunc("GET /api/tasks/{id}/watchers", a.apiWatchers)
	mux.HandleFunc("POST /api/tasks/{id}/watch", a.apiWatch)
}

func (a *app) apiNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lim, _ := strconv.Atoi(q.Get("limit"))
	ns, unread, err := a.store.Notifications(r.Context(), store.NotifyFilter{Who: q.Get("who"), UnreadOnly: truthy(q.Get("unread")), Limit: lim})
	reply(w, r, http.StatusOK, map[string]any{"notifications": ns, "unread": unread}, err)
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
	ws, err := a.store.Watchers(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"watchers": ws}, err)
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
