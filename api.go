package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// REST под /api. Ответы — JSON; ошибки — {"error": "..."} с 400/404/500.

func (a *app) routesAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks", a.apiList)
	mux.HandleFunc("POST /api/tasks", a.apiCreate)
	mux.HandleFunc("POST /api/tasks/bulk", a.apiBulk)
	mux.HandleFunc("GET /api/tasks/{id}", a.apiGet)
	mux.HandleFunc("PATCH /api/tasks/{id}", a.apiUpdate)
	mux.HandleFunc("POST /api/tasks/{id}/comments", a.apiComment)
	mux.HandleFunc("POST /api/tasks/{id}/links", a.apiLink)
	mux.HandleFunc("DELETE /api/tasks/{id}/links", a.apiUnlink)
	mux.HandleFunc("POST /api/tasks/{id}/move", a.apiMove)
	mux.HandleFunc("GET /api/summary", a.apiSummary)
	mux.HandleFunc("POST /api/admin/backup", a.apiBackup)
	mux.HandleFunc("GET /api/meta", a.apiMeta)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, ErrInvalid):
		code = http.StatusBadRequest
	default:
		log.Printf("ошибка: %v", err)
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return invalid("тело запроса: %v", err)
	}
	if err := json.Unmarshal(body, v); err != nil {
		if errors.Is(err, ErrInvalid) {
			return err
		}
		return invalid("JSON: %v", err)
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.PathValue("id"), "#"), 10, 64)
	if err != nil || id <= 0 {
		return 0, invalid("номер задачи %q", r.PathValue("id"))
	}
	return id, nil
}

func truthy(v string) bool {
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on", "да":
		return true
	}
	return false
}

// filterFromQuery — общий разбор фильтров для REST и страниц интерфейса.
func filterFromQuery(q url.Values) (Filter, error) {
	f := Filter{
		Project:         q.Get("project"),
		Tag:             q.Get("tag"),
		Q:               q.Get("q"),
		Assignee:        q.Get("assignee"),
		Blocked:         truthy(q.Get("blocked")),
		HasOpenBlockers: truthy(q.Get("has_open_blockers")),
		DueBefore:       q.Get("due_before"),
		Unestimated:     truthy(q.Get("unestimated")),
		Backlog:         truthy(q.Get("backlog")),
		IncludeArchived: truthy(q.Get("include_archived")) || truthy(q.Get("archived")),
		Sort:            q.Get("sort"),
	}
	for _, st := range q["status"] {
		for _, p := range strings.Split(st, ",") {
			if p = strings.TrimSpace(p); p != "" {
				f.Status = append(f.Status, p)
			}
		}
	}
	if v := q.Get("priority"); v != "" {
		p, err := ParsePriority(v)
		if err != nil {
			return f, err
		}
		f.Priority = &p
	}
	if v := q.Get("parent"); v != "" {
		n, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64)
		if err != nil {
			return f, invalid("parent %q", v)
		}
		f.Parent = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return f, invalid("limit %q", v)
		}
		f.Limit = n
	}
	return f, nil
}

func (a *app) apiList(w http.ResponseWriter, r *http.Request) {
	f, err := filterFromQuery(r.URL.Query())
	if err != nil {
		writeErr(w, err)
		return
	}
	tasks, err := a.store.List(r.Context(), f)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "count": len(tasks)})
}

// createRequest — NewTask плюс связи, которые удобно задать сразу.
type createRequest struct {
	NewTask
	Parent    int64   `json:"parent"`
	BlockedBy []int64 `json:"blocked_by"`
}

// UnmarshalJSON терпит priority числом и estimate/value строкой из форм.
func (c *createRequest) UnmarshalJSON(b []byte) error {
	type plain createRequest
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if v, ok := raw["priority"]; ok && len(v) > 0 && v[0] != '"' && string(v) != "null" {
		raw["priority"] = json.RawMessage(strconv.Quote(string(v)))
	}
	for _, k := range []string{"estimate", "value", "estimate_hours", "parent"} {
		if v, ok := raw[k]; ok && len(v) > 1 && v[0] == '"' {
			var str string
			json.Unmarshal(v, &str)
			str = strings.TrimPrefix(strings.TrimSpace(str), "#")
			if str == "" {
				delete(raw, k)
				continue
			}
			raw[k] = json.RawMessage(str)
		}
	}
	fixed, _ := json.Marshal(raw)
	var p plain
	if err := json.Unmarshal(fixed, &p); err != nil {
		return invalid("%v", err)
	}
	*c = createRequest(p)
	return nil
}

func (a *app) createWithLinks(r *http.Request, req createRequest) (*Task, error) {
	t, err := a.store.Create(r.Context(), req.NewTask)
	if err != nil {
		return nil, err
	}
	if req.Parent != 0 {
		if err := a.store.Link(r.Context(), t.ID, "subtask_of", req.Parent, req.Author); err != nil {
			return t, err
		}
	}
	for _, b := range req.BlockedBy {
		if err := a.store.Link(r.Context(), t.ID, "blocked_by", b, req.Author); err != nil {
			return t, err
		}
	}
	return a.store.Get(r.Context(), t.ID)
}

func (a *app) apiCreate(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	t, err := a.createWithLinks(r, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (a *app) apiGet(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	d, err := a.store.Detail(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *app) apiUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var p Patch
	if err := readJSON(r, &p); err != nil {
		writeErr(w, err)
		return
	}
	t, err := a.store.Update(r.Context(), id, p)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (a *app) apiComment(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var req struct{ Author, Text string }
	if err := readJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	e, err := a.store.Comment(r.Context(), id, req.Author, req.Text)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

type linkRequest struct {
	Type   string `json:"type"`
	To     int64  `json:"to"`
	Author string `json:"author"`
}

func (a *app) apiLink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var req linkRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.store.Link(r.Context(), id, req.Type, req.To, req.Author); err != nil {
		writeErr(w, err)
		return
	}
	d, err := a.store.Detail(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// DELETE /api/tasks/{id}/links?type=blocks&to=5&author=...
func (a *app) apiUnlink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	q := r.URL.Query()
	to, err := strconv.ParseInt(strings.TrimPrefix(q.Get("to"), "#"), 10, 64)
	if err != nil {
		writeErr(w, invalid("to %q", q.Get("to")))
		return
	}
	if err := a.store.Unlink(r.Context(), id, q.Get("type"), to, q.Get("author")); err != nil {
		writeErr(w, err)
		return
	}
	d, err := a.store.Detail(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *app) apiMove(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var req struct {
		Before int64  `json:"before"`
		After  int64  `json:"after"`
		Author string `json:"author"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	t, err := a.store.Move(r.Context(), id, req.Before, req.After, req.Author)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// POST /api/tasks/bulk {"ids":[1,2], "status":"in_progress", "author":"владелец"}
func (a *app) apiBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []int64 `json:"ids"`
		Status string  `json:"status"`
		Author string  `json:"author"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if !validStatus(req.Status) {
		writeErr(w, invalid("статус %q", req.Status))
		return
	}
	out := []*Task{}
	for _, id := range req.IDs {
		st := req.Status
		t, err := a.store.Update(r.Context(), id, Patch{Status: &st, Author: req.Author})
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, t)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out, "count": len(out)})
}

func (a *app) apiSummary(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.Summary(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		*Summary
		Backup *BackupStatus `json:"backup,omitempty"`
	}{s, a.backups.Status()})
}

// POST /api/admin/backup — снимок базы сейчас, не дожидаясь суточного.
// Отвечает статусом снимка: 200 — записан и проверен, 500 — нет (причина в error).
func (a *app) apiBackup(w http.ResponseWriter, r *http.Request) {
	if a.backups == nil {
		http.NotFound(w, r)
		return
	}
	s, err := a.backups.Run(r.Context())
	code := http.StatusOK
	if err != nil {
		code = http.StatusInternalServerError
	}
	writeJSON(w, code, s)
}

// GET /api/meta — словари для клиентов: статусы, типы связей, шкала оценок.
func (a *app) apiMeta(w http.ResponseWriter, r *http.Request) {
	projects, _ := a.store.Projects(r.Context())
	tags, _ := a.store.Tags(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"statuses":   statuses,
		"labels":     statusLabels,
		"link_types": LinkTypes,
		"points":     pointScale,
		"priorities": []string{"P0", "P1", "P2", "P3"},
		"projects":   projects,
		"tags":       tags,
	})
}
