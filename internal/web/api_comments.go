package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Комментарии и лента по REST:
//
//	PATCH  /api/comments/{id}           — {"author", "text"}: правка своего; прежний текст — в историю
//	DELETE /api/comments/{id}?author=   — удалить (по токену — только свой; владелец — любой)
//	GET    /api/comments/{id}/history   — запись и её прежние тексты
//	GET    /api/activity?project=&author=&kind=&before=&limit=  — лента, свежее сверху
func (a *app) routesComments(mux *http.ServeMux) {
	mux.HandleFunc("PATCH /api/comments/{id}", a.apiCommentEdit)
	mux.HandleFunc("DELETE /api/comments/{id}", a.apiCommentDelete)
	mux.HandleFunc("GET /api/comments/{id}/history", a.apiCommentHistory)
	mux.HandleFunc("DELETE /api/comments/{id}/history", a.apiCommentPurge)
	mux.HandleFunc("GET /api/activity", a.apiActivity)
	mux.HandleFunc("GET /api/roadmap", a.apiRoadmap)
}

// apiRoadmap — GET /api/roadmap?project=&closed=1 — эпики проекта на шкале времени.
func (a *app) apiRoadmap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("project") == "" {
		writeErr(w, r, i18n.Invalid("err.api.need_project"))
		return
	}
	rm, err := view.RoadmapOf(r.Context(), a.store, q.Get("project"), truthy(q.Get("closed")))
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
		Author string `json:"author"`
		Text   string `json:"text"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := a.store.EditComment(r.Context(), id, req.Author, req.Text, canAnyAuthor(r))
	reply(w, r, http.StatusOK, e, err)
}

func (a *app) apiCommentDelete(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.store.DeleteComment(r.Context(), id, r.URL.Query().Get("author"), canAnyAuthor(r))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

func (a *app) apiCommentHistory(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	e, revs, err := a.store.CommentHistory(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"entry": e, "revisions": revs}, err)
}

// apiCommentPurge — DELETE /api/comments/{id}/history: стереть прежние
// тексты навсегда. Только владелец в интерфейсе: по токену — никогда, даже
// с TASKBOARD_OWNER_BEARER.
func (a *app) apiCommentPurge(w http.ResponseWriter, r *http.Request) {
	id, err := entryID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if authOf(r) == viaBearer {
		writeErr(w, r, i18n.Forbidden("err.comment.erase_owner_only"))
		return
	}
	n, err := a.store.PurgeCommentHistory(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"purged": n}, err)
}

func (a *app) apiActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	lim, _ := strconv.Atoi(q.Get("limit"))
	items, more, err := a.store.Activity(r.Context(), store.ActivityFilter{Project: q.Get("project"), Author: q.Get("author"),
		Kind: q.Get("kind"), Before: before, Limit: lim})
	out := map[string]any{"activity": items}
	if more && len(items) > 0 {
		out["next_before"] = items[len(items)-1].ID
	}
	reply(w, r, http.StatusOK, out, err)
}

const (
	journalDefaultLimit = 50
	journalMaxLimit     = 500
)

// apiJournal — GET /api/tasks/{id}/comments и /events ?limit=&before=&after=&author=&role=&max_text=.
// Страница хронологическая: без after — последние limit (before — перед записью с таким id),
// с after — первые limit после неё. Удалённые комментарии — как в журнале карточки.
func (a *app) apiJournal(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		num := func(name string, def int64) (int64, error) {
			v := q.Get(name)
			if v == "" {
				return def, nil
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return 0, i18n.Invalid("err.read.bad_param", name, v)
			}
			return n, nil
		}
		var f view.EntryFilter
		var err error
		var limit, maxText int64
		if limit, err = num("limit", journalDefaultLimit); err == nil {
			if limit == 0 || limit > journalMaxLimit {
				err = i18n.Invalid("err.read.bad_param", "limit", q.Get("limit"))
			}
		}
		if err == nil {
			f.Before, err = num("before", 0)
			f.HasBefore = q.Has("before")
		}
		if err == nil {
			f.After, err = num("after", 0)
			f.HasAfter = q.Has("after")
		}
		if err == nil && f.HasBefore && f.HasAfter {
			err = i18n.Invalid("err.read.bad_param", "after", q.Get("after")+" (with before)")
		}
		if err == nil {
			maxText, err = num("max_text", 0)
		}
		if err != nil {
			writeErr(w, r, err)
			return
		}
		f.Limit, f.Author, f.Role = int(limit), strings.TrimSpace(q.Get("author")), strings.ToLower(strings.TrimSpace(q.Get("role")))
		id, err := a.pathID(r)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		d, err := a.store.Detail(r.Context(), id)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		page, err := view.ReadJournal(d.Log, kind, f, int(maxText))
		reply(w, r, http.StatusOK, page, err)
	}
}
