package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"reflect"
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
	mux.HandleFunc("GET /api/fields", a.apiFields)
	a.routesSettings(mux)
	a.routesPlanning(mux)
	a.routesSearch(mux)
	a.routesReports(mux)
	a.routesAttach(mux)
	a.routesNotify(mux)
	a.routesComments(mux)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

// errUnsupportedMedia — тело записи не JSON. Отказ здесь — половина защиты
// от CSRF: text/plain браузер шлёт с чужого сайта без preflight, а
// application/json — нет.
var errUnsupportedMedia = &MsgError{Key: "err.body.media"}

func errCode(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrConflict):
		return http.StatusConflict
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, errUnsupportedMedia):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, ErrInvalid):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	code := errCode(err)
	if code == http.StatusInternalServerError {
		log.Printf("ошибка: %v", err)
	}
	lang := apiLang(r)
	body := map[string]any{"error": errText(lang, err), "code": errKey(err)}
	var be *BulkError
	if errors.As(err, &be) {
		body["failures"] = be.localFailures(lang)
	}
	var we *WarnError
	if errors.As(err, &we) {
		body["warnings"] = we.Warnings
		body["unmet"] = we.Unmet
	}
	var ce *ConfirmError
	if errors.As(err, &ce) {
		body["confirm_required"] = true
		body["count"] = ce.Count
		if ce.Tasks != nil {
			body["tasks"] = ce.Tasks
		}
	}
	var cme *CommandError
	if errors.As(err, &cme) {
		body["offset"] = cme.Offset
		body["length"] = cme.Length
		if len(cme.Expected) > 0 {
			body["expected"] = cme.Expected
		}
	}
	var le *LabelsError
	if errors.As(err, &le) {
		body["unknown_labels"] = le.Missing
		body["labels"] = le.Existing
	}
	writeJSON(w, code, body)
}

// isJSON — Content-Type запроса application/json (параметры вроде charset не мешают).
func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// requireJSON отклоняет запись под /api с телом не-JSON (415) — даже если
// обработчик тела не читает, как POST /api/admin/backup.
func requireJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if strings.HasPrefix(r.URL.Path, "/api/") && !isJSON(r) && !isUpload(r) {
				writeErr(w, r, errUnsupportedMedia)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isUpload — загрузка вложения: тело — сам файл. От подделки с чужого сайта защищает
// обязательный X-Filename (нестандартный заголовок требует preflight) и Origin для cookie.
func isUpload(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/tasks/")
	i := strings.IndexByte(p, '/')
	return p != r.URL.Path && i > 0 && p[i:] == "/attachments"
}

// maxJSONBody — потолок тела JSON-запроса под /api.
const maxJSONBody = 1 << 20

func readJSON(r *http.Request, v any) error { return readJSONMax(r, v, maxJSONBody) }

// readJSONMax — то же с потолком тела: больше — отказ с понятной причиной,
// а не обрезанный JSON.
func readJSONMax(r *http.Request, v any, max int64) error {
	if !isJSON(r) {
		return errUnsupportedMedia
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return invalid("err.body.read", err)
	}
	if int64(len(body)) > max {
		return invalid("err.body.too_large", max>>10)
	}
	return decodeBody(body, v, r.URL.Query().Get("author"))
}

// decodeBody — строгий разбор тела: неизвестное поле — отказ, а не молча пропущенная
// правка. author вынимается из тела и ставится в поле Author, если оно есть.
func decodeBody(body []byte, v any, author string) error {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) == nil && obj != nil {
		if _, ok := obj["author"]; ok {
			delete(obj, "author")
			body, _ = json.Marshal(obj)
		}
	}
	if err := strictUnmarshal(body, v); err != nil {
		return err
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.Elem().Kind() == reflect.Struct {
		if f := rv.Elem().FieldByName("Author"); f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
			f.SetString(author)
		}
	}
	return nil
}

// strictUnmarshal — json.Unmarshal без неизвестных полей и без хвоста после
// значения; ошибка — понятная.
func strictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = invalid("err.body.extra")
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrInvalid) {
		return err
	}
	if f, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return invalid("err.body.unknown_field", f)
	}
	return invalid("err.body.json", err)
}

// pathID — задача из пути: номер (12, #12) или ключ (TSK-12, в том числе прежний).
func (a *app) pathID(r *http.Request) (int64, error) {
	return a.store.Resolve(r.Context(), r.PathValue("id"))
}

// wantShort — ?short=1: короткий ответ на запись вместо полной карточки (по умолчанию ответ прежний).
func wantShort(r *http.Request) bool { return truthy(r.URL.Query().Get("short")) }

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
		FixVersion:      q.Get("fix_version"),
		Sprint:          q.Get("sprint"),
		Tag:             q.Get("tag"),
		Q:               q.Get("q"),
		Assignee:        q.Get("assignee"),
		Blocked:         truthy(q.Get("blocked")),
		HasOpenBlockers: truthy(q.Get("has_open_blockers")),
		DueBefore:       q.Get("due_before"),
		Unestimated:     truthy(q.Get("unestimated")),
		Backlog:         truthy(q.Get("backlog")),
		IncludeArchived: truthy(q.Get("include_archived")) || truthy(q.Get("archived")),
		ArchivedProject: truthy(q.Get("archived_projects")),
		Sort:            q.Get("sort"),
		JQL:             q.Get("jql"),
	}
	for _, c := range q["type"] {
		for _, p := range strings.Split(c, ",") {
			if p = strings.TrimSpace(p); p != "" {
				f.Type = append(f.Type, p)
			}
		}
	}
	for _, c := range q["category"] {
		for _, p := range strings.Split(c, ",") {
			if p = strings.TrimSpace(p); p != "" {
				f.Category = append(f.Category, p)
			}
		}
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
			f.ParentRef = v // ключ: разрешит List
		}
		f.Parent = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return f, invalid("err.api.limit", v)
		}
		f.Limit = n
	}
	return f, nil
}

func (a *app) apiList(w http.ResponseWriter, r *http.Request) {
	f, err := filterFromQuery(r.URL.Query())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tasks, err := a.store.List(r.Context(), f)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	o, err := readOptsFromQuery(r.URL.Query())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	proj, err := readTasks(tasks, o)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": proj, "count": len(tasks)})
}

// createRequest — NewTask (вместе со связями, которые удобно задать сразу)
// с терпимым разбором полей из форм.
type createRequest struct {
	NewTask
	parentKey string // parent ключом (TSK-12): разрешается в apiCreate
}

// UnmarshalJSON терпит priority числом и estimate/value строкой из форм.
func (c *createRequest) UnmarshalJSON(b []byte) error {
	type plain createRequest
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	var parentKey string
	if p := coerceREST(raw, restCreate); p != nil {
		parentKey = *p
	}
	fixed, _ := json.Marshal(raw)
	var p plain
	if err := strictUnmarshal(fixed, &p); err != nil {
		return err
	}
	*c = createRequest(p)
	c.parentKey = parentKey
	return nil
}

func (a *app) apiCreate(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	if req.parentKey != "" {
		id, err := a.store.Resolve(r.Context(), req.parentKey)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		req.Parent = id
	}
	if wantShort(r) {
		nid, t, _, err := a.store.createRaw(r.Context(), req.NewTask)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, shortNew(nid, t, requestedKeys(req.NewTask, true)))
		return
	}
	t, err := a.store.Create(r.Context(), req.NewTask)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (a *app) apiGet(w http.ResponseWriter, r *http.Request) {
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
	o, err := readOptsFromQuery(r.URL.Query())
	if err == nil {
		var out any
		if out, err = readDetail(d, o, false); err == nil {
			writeJSON(w, http.StatusOK, out)
			return
		}
	}
	writeErr(w, r, err)
}

func (a *app) apiUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var p Patch
	if err := readJSON(r, &p); err != nil {
		writeErr(w, r, err)
		return
	}
	if wantShort(r) {
		before, after, err := a.store.UpdateWithBefore(r.Context(), id, p)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, shortUpdate(before, after, patchKeys(p)))
		return
	}
	t, err := a.store.Update(r.Context(), id, p)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (a *app) apiComment(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var req struct{ Author, Text string }
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := a.store.Comment(r.Context(), id, req.Author, req.Text)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if wantShort(r) {
		o := a.store.shortTouch(r.Context(), id, "comment", true)
		o.CommentID = &e.ID
		writeJSON(w, http.StatusCreated, o)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

type linkRequest struct {
	Type   string `json:"type"`
	To     any    `json:"to"` // номер или ключ
	Author string `json:"author"`
}

func (a *app) apiLink(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var req linkRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	to, err := a.store.ResolveAny(r.Context(), req.To)
	if err == nil && to == 0 {
		err = invalid("err.api.need_to")
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	added, err := a.store.LinkAdded(r.Context(), id, req.Type, to, req.Author)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if wantShort(r) {
		writeJSON(w, http.StatusOK, a.store.shortTouch(r.Context(), id, "link", added))
		return
	}
	d, err := a.store.Detail(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// DELETE /api/tasks/{id}/links?type=blocks&to=5&author=...
func (a *app) apiUnlink(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	q := r.URL.Query()
	to, err := a.store.Resolve(r.Context(), q.Get("to"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if err := a.store.Unlink(r.Context(), id, q.Get("type"), to, q.Get("author")); err != nil {
		writeErr(w, r, err)
		return
	}
	d, err := a.store.Detail(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *app) apiMove(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var req struct {
		Before int64  `json:"before"`
		After  int64  `json:"after"`
		Author string `json:"author"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	t, err := a.store.Move(r.Context(), id, req.Before, req.After, req.Author)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// POST /api/tasks/bulk {"ids":[…], "status"|"category":…, поля…}. Всё или ничего: при отказе
// хоть одной задачи не меняется ни одна, ответ (400) перечисляет failures.
func (a *app) apiBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BulkInput
		IDs []any `json:"ids"`
	}
	if err := readJSONMax(r, &req, 64<<10); err != nil {
		writeErr(w, r, err)
		return
	}
	// Потолок — до разбора ключей: 10 000 ключей не должны стоить 10 000 запросов.
	if len(req.IDs) > bulkMax {
		writeErr(w, r, invalid("err.bulk.too_many", len(req.IDs), bulkMax))
		return
	}
	for _, v := range req.IDs {
		id, err := a.store.ResolveAny(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		req.BulkInput.IDs = append(req.BulkInput.IDs, id)
	}
	if wantShort(r) {
		out, err := a.store.shortBulk(r.Context(), req.BulkInput, func() (*BulkResult, error) { return a.store.BulkEdit(r.Context(), req.BulkInput) })
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out, err := a.store.BulkEdit(r.Context(), req.BulkInput)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *app) apiSummary(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.Summary(r.Context(), truthy(r.URL.Query().Get("archived_projects")))
	if err != nil {
		writeErr(w, r, err)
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
	if err := requireAdmin(r.Context()); err != nil {
		writeErr(w, r, err)
		return
	}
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

// GET /api/meta — словари для клиентов: процессы, категории, типы связей,
// шкала оценок, проекты и метки.
func (a *app) apiMeta(w http.ResponseWriter, r *http.Request) {
	m, err := a.store.Meta(r.Context(), truthy(r.URL.Query().Get("include_archived")), langOf(r))
	reply(w, r, http.StatusOK, m, err)
}

// Meta — словари для клиентов; общий для REST и MCP.
func (s *Store) Meta(ctx context.Context, archived bool, lang string) (map[string]any, error) {
	projects, err := s.Projects(ctx, archived)
	if err != nil {
		return nil, err
	}
	labels, err := s.Labels(ctx)
	if err != nil {
		return nil, err
	}
	wfs, err := s.Workflows(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"workflows":  wfs,
		"categories": categoryViews(lang),
		"link_types": LinkTypes,
		"types":      taskTypes,
		"points":     pointScale,
		"priorities": []string{"P0", "P1", "P2", "P3"},
		"projects":   projects,
		"labels":     labels,
	}, nil
}
