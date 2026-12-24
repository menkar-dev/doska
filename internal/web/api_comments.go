package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

// Комментарии и лента по REST:
//
//	PATCH  /api/comments/{id}           — {"author", "text"}: правка своего; прежний текст — в историю
//	DELETE /api/comments/{id}?author=   — удалить (по токену — только свой; владелец — любой)
//	GET    /api/comments/{id}/history   — запись и её прежние тексты
//	GET    /api/v1/activity?project=&author=&kind=&limit=&sort=&cursor=  — лента, свежее сверху
func (a *app) routesComments(mux *router) {
	mux.api("PATCH /comments/{id}", a.apiCommentEdit)
	mux.api("DELETE /comments/{id}", a.apiCommentDelete)
	mux.api("GET /comments/{id}/history", a.apiCommentHistory)
	mux.api("DELETE /comments/{id}/history", a.apiCommentPurge)
	mux.api("GET /activity", a.apiActivity)
	mux.api("GET /roadmap", a.apiRoadmap)
}

// apiRoadmap — GET /api/roadmap?project=&closed=1 — эпики проекта на шкале времени.
func (a *app) apiRoadmap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("project") == "" {
		writeErr(w, r, i18n.Invalid("err.api.need_project"))
		return
	}
	rm, err := a.svc.Reports().Roadmap(r.Context(), q.Get("project"), truthy(q.Get("closed")))
	reply(w, r, http.StatusOK, rm, err)
}

func entryID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, i18n.Invalid("err.comment.bad_number", r.PathValue("id"))
	}
	return id, nil
}

func (a *app) apiCommentEdit(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var req struct {
		Author string            `json:"author"`
		Text   string            `json:"text"`
		IfSeen map[string]string `json:"if_seen"` // {"text": …} — текст, который видел клиент
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := a.svc.Comments().Edit(r.Context(), id, req.Author, req.Text, req.IfSeen)
	reply(w, r, http.StatusOK, e, err)
}

func (a *app) apiCommentDelete(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.svc.Comments().Delete(r.Context(), id, r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

func (a *app) apiCommentHistory(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	h, err := a.svc.Comments().History(r.Context(), id)
	reply(w, r, http.StatusOK, h, err)
}

// apiCommentPurge — DELETE /api/comments/{id}/history: стереть прежние
// тексты навсегда. Только в интерфейсе и по праву administer (сервис): по токену — никогда, даже
// с TASKBOARD_OWNER_BEARER.
func (a *app) apiCommentPurge(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	n, err := a.svc.Comments().PurgeHistory(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"purged": n}, err)
}

func (a *app) apiActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pr, err := parsePage(q, idPaging, queryKey(r))
	var after int64
	if err == nil {
		after, err = pr.numAfter()
	}
	if err == nil {
		err = enumParam(q, "kind", "comment", "event")
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Comments().Activity(r.Context(), service.ActivityQueryDTO{Project: q.Get("project"), Author: q.Get("author"),
		Kind: strings.ToLower(q.Get("kind")), Limit: pr.Limit, Page: true, After: after, Asc: !pr.Desc(), WithTotal: true})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var tp *int
	if p.Total >= 0 {
		tp = &p.Total
	}
	writeJSON(w, http.StatusOK, pr.EnvelopeTotal(p.Items, p.More, tp, p.LastID))
}

// idPaging — коллекции, растущие по id и листаемые в SQL: свежие сверху или от старых.
var idPaging = stdPaging("-created", "created")

var journalPaging = pageSpec{DefaultLimit: 50, MaxLimit: 500, Sorts: []string{"-created", "created"}}

// apiJournal — GET /api/v1/issues/{id}/comments и /events
// ?limit=&sort=-created|created&cursor=&author=&role=&max_text=.
// next_cursor из ответа отдаётся обратно как cursor с теми же sort и фильтрами.
// Удалённые комментарии — как в журнале карточки.
func (a *app) apiJournal(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := view.EntryFilter{Author: strings.TrimSpace(q.Get("author")), Role: strings.ToLower(strings.TrimSpace(q.Get("role")))}
		pr, err := parsePage(q, journalPaging, canonAPIPath(r.URL.Path)+"\x00"+f.Author+"\x00"+f.Role)
		var maxText int
		if err == nil {
			maxText, err = nonNegParam(q, "max_text", 0)
		}
		if err != nil {
			writeErr(w, r, err)
			return
		}
		id, err := a.pathID(r)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		d, err := a.svc.Tasks().Detail(r.Context(), id)
		if err == nil && f.Role != "" {
			f.RoleOf, err = a.svc.Agents().RoleOf(r.Context())
		}
		if err != nil {
			writeErr(w, r, err)
			return
		}
		page, err := view.ReadJournal(service.EntryDTOs(d.Log), kind, f, view.JournalReq{Desc: pr.Desc(), After: pr.After(), HasAfter: pr.HasAfter, Limit: pr.Limit, MaxText: maxText})
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, pr.Envelope(page.Items, page.HasMore, page.Total, page.LastID))
	}
}
