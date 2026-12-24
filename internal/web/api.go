package web

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/view"
)

// REST под /api/v1 (старые /api/... — алиасы, см. routes.go). Ответы — JSON; ошибки — {"error": "..."} с 400/404/500.

func (a *app) routesAPI(mux *router) {
	mux.api("GET /issues", a.apiList)
	mux.api("POST /issues", a.apiCreate)
	mux.api("POST /issues/bulk", a.apiBulk)
	mux.api("GET /issues/{id}", a.apiGet)
	mux.api("PATCH /issues/{id}", a.apiUpdate)
	mux.api("POST /issues/{id}/comments", a.apiComment)
	mux.api("GET /issues/{id}/comments", a.apiJournal("comment"))
	mux.api("GET /issues/{id}/events", a.apiJournal("event"))
	mux.api("POST /issues/{id}/links", a.apiLink)
	mux.api("DELETE /issues/{id}/links", a.apiUnlink)
	mux.api("POST /issues/{id}/move", a.apiMove)
	mux.api("GET /summary", a.apiSummary)
	mux.api("POST /admin/backup", a.apiBackup)
	mux.api("GET /meta", a.apiMeta)
	mux.api("GET /fields", a.apiFields)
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

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	code := i18n.ErrCode(err)
	logFailure(r, code, err)
	lang := apiLang(r)
	body := map[string]any{"error": i18n.ErrText(lang, err), "code": i18n.ErrKey(err)}
	var be *store.BulkError
	if errors.As(err, &be) {
		body["failures"] = be.LocalFailures(lang)
	}
	var we *store.WarnError
	if errors.As(err, &we) {
		body["warnings"] = we.Warnings
		body["unmet"] = we.Unmet
	}
	var ce *store.ConfirmError
	if errors.As(err, &ce) {
		body["confirm_required"] = true
		body["count"] = ce.Count
		if ce.Tasks != nil {
			body["tasks"] = ce.Tasks
		}
	}
	var cme *jql.CommandError
	if errors.As(err, &cme) {
		body["offset"] = cme.Offset
		body["length"] = cme.Length
		if len(cme.Expected) > 0 {
			body["expected"] = cme.Expected
		}
	}
	var le *store.LabelsError
	if errors.As(err, &le) {
		body["unknown_labels"] = le.Missing
		body["labels"] = le.Existing
	}
	if changes, now := service.SeenConflict(lang, err); changes != nil {
		body["changes"] = changes
		if now != nil {
			body["now"] = now
		}
	}
	writeJSON(w, code, body)
}

// isJSON — Content-Type запроса application/json (параметры вроде charset не мешают).
func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// requireJSON отклоняет запись под /api с телом не-JSON (415) — даже если
// обработчик тела не читает, как POST /api/v1/admin/backup.
func requireJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if strings.HasPrefix(r.URL.Path, "/api/") && !isJSON(r) && !isUpload(r) {
				writeErr(w, r, i18n.ErrUnsupportedMedia)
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
	path := canonAPIPath(r.URL.Path)
	p := strings.TrimPrefix(path, "/api/tasks/")
	i := strings.IndexByte(p, '/')
	return p != path && i > 0 && p[i:] == "/attachments"
}

// maxJSONBody — потолок тела JSON-запроса под /api.
const maxJSONBody = 1 << 20

func readJSON(r *http.Request, v any) error { return readJSONMax(r, v, maxJSONBody) }

// readJSONMax — то же с потолком тела: больше — отказ с понятной причиной,
// а не обрезанный JSON.
func readJSONMax(r *http.Request, v any, max int64) error {
	if !isJSON(r) {
		return i18n.ErrUnsupportedMedia
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return i18n.Invalid("err.body.read", err)
	}
	if int64(len(body)) > max {
		return i18n.Invalid("err.body.too_large", max>>10)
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
	if err := store.StrictUnmarshal(body, v); err != nil {
		return err
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.Elem().Kind() == reflect.Struct {
		if f := rv.Elem().FieldByName("Author"); f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
			f.SetString(author)
		}
	}
	return nil
}

// pathID — задача из пути: номер (12, #12) или ключ (TSK-12, в том числе прежний).
func (a *app) pathID(r *http.Request) (int64, error) {
	return a.svc.Resolve(r.Context(), r.PathValue("id"))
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
func filterFromQuery(q url.Values) (store.Filter, error) {
	f := store.Filter{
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
		p, err := issue.ParsePriority(v)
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
	return f, nil
}

var (
	taskTypes      = []string{"task", "bug", "story", "epic", "subtask"}
	taskCategories = []string{"backlog", "active", "waiting", "done", "cancelled"}
)

// taskPage — общая часть списка и поиска: порядок (без явного sort с JQL — порядок самого
// запроса), срез по курсору и проекция полей. Вне постраничности хранилищу sort и limit не
// передаются.
func taskPage(w http.ResponseWriter, r *http.Request, q url.Values, byJQL bool, load func() ([]*store.Task, error), wrap func(pageOf, []*store.Task) any) {
	if err := firstErr(enumParam(q, "type", taskTypes...), enumParam(q, "category", taskCategories...)); err != nil {
		writeErr(w, r, err)
		return
	}
	ss := taskSorts()
	if q.Get("sort") == "" {
		switch {
		case byJQL:
			ss.names = append([]string{"jql"}, ss.names...)
		case truthy(q.Get("backlog")):
			ss.names = append([]string{"rank"}, ss.names...) // бэклог — в порядке ранга, как отдаёт хранилище
		}
	}
	pr, err := parsePage(q, ss.spec(), queryKey(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	o, err := view.ReadOptsFromQuery(q)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tasks, err := load()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	page, env, err := paginate(pr, tasks, func(t *store.Task) string { return itoa(t.ID) }, ss.keys[pr.Sort])
	if err == nil {
		env.Items, err = view.ReadTasks(service.NewTaskDTOs(page), o)
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var out any = env
	if wrap != nil {
		out = wrap(env, tasks)
	}
	writeJSON(w, http.StatusOK, out)
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func (a *app) apiList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := filterFromQuery(q)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	f.Limit, f.Sort = 0, ""
	taskPage(w, r, q, f.JQL != "", func() ([]*store.Task, error) { return a.svc.Tasks().List(r.Context(), f) }, nil)
}

// createRequest — NewTask (вместе со связями, которые удобно задать сразу)
// с терпимым разбором полей из форм.
type createRequest struct {
	service.TaskCreateDTO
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
	if p := jql.CoerceREST(raw, jql.RestCreate); p != nil {
		parentKey = *p
	}
	fixed, _ := json.Marshal(raw)
	var p plain
	if err := store.StrictUnmarshal(fixed, &p); err != nil {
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
		id, err := a.svc.Resolve(r.Context(), req.parentKey)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		req.Parent = id
	}
	res, err := a.svc.Tasks().Create(r.Context(), req.TaskCreateDTO)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if wantShort(r) {
		writeJSON(w, http.StatusCreated, view.ShortNew(res.ID, res.Task, view.RequestedKeys(req.TaskCreateDTO, true)))
		return
	}
	t, err := res.Full()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, service.NewTaskDTO(t))
}

func (a *app) apiGet(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	d, err := a.svc.Tasks().Detail(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	o, err := view.ReadOptsFromQuery(r.URL.Query())
	if err == nil && o.View != "" {
		o.RoleOf, err = a.svc.Agents().RoleOf(r.Context())
	}
	if err == nil {
		var out any
		if out, err = view.ReadDetail(service.NewTaskDetailDTO(d), o, false); err == nil {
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
	var p service.TaskPatchDTO
	if err := readJSON(r, &p); err != nil {
		writeErr(w, r, err)
		return
	}
	short := wantShort(r)
	res, err := a.svc.Tasks().Update(r.Context(), id, p, short || p.Assignee != nil)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	a.launchAssigned(r, res.Before, res.After)
	if short {
		writeJSON(w, http.StatusOK, view.ShortUpdate(res.Before, res.After, view.PatchKeys(p)))
		return
	}
	t, err := res.Full()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, service.NewTaskDTO(t))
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
	e, err := a.svc.Comments().Add(r.Context(), id, req.Author, req.Text)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if wantShort(r) {
		o := view.ShortTouch(r.Context(), a.store, id, "comment", true)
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
	to, err := a.svc.RefRequired(r.Context(), req.To, func() error { return i18n.Invalid("err.api.need_to") })
	if err != nil {
		writeErr(w, r, err)
		return
	}
	added, err := a.svc.Links().Link(r.Context(), id, service.LinkInputDTO{Type: req.Type, To: to, Author: req.Author})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if wantShort(r) {
		writeJSON(w, http.StatusOK, view.ShortTouch(r.Context(), a.store, id, "link", added))
		return
	}
	d, err := a.svc.Tasks().Detail(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, service.NewTaskDetailDTO(d))
}

// DELETE /api/v1/issues/{id}/links?type=blocks&to=5&author=...
func (a *app) apiUnlink(w http.ResponseWriter, r *http.Request) {
	id, err := a.pathID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	q := r.URL.Query()
	to, err := a.svc.Resolve(r.Context(), q.Get("to"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if err := a.svc.Links().Unlink(r.Context(), id, service.LinkInputDTO{Type: q.Get("type"), To: to, Author: q.Get("author")}); err != nil {
		writeErr(w, r, err)
		return
	}
	d, err := a.svc.Tasks().Detail(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, service.NewTaskDetailDTO(d))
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
	t, err := a.svc.Tasks().Move(r.Context(), id, req.Before, req.After, req.Author)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, service.NewTaskDTO(t))
}

// POST /api/v1/issues/bulk {"ids":[…], "status"|"category":…, поля…}. Всё или ничего: при отказе
// хоть одной задачи не меняется ни одна, ответ (400) перечисляет failures.
func (a *app) apiBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		service.TaskBulkDTO
		IDs []any `json:"ids"`
	}
	if err := readJSONMax(r, &req, 64<<10); err != nil {
		writeErr(w, r, err)
		return
	}
	// Потолок — до разбора ключей: 10 000 ключей не должны стоить 10 000 запросов.
	if len(req.IDs) > store.BulkMax {
		writeErr(w, r, i18n.Invalid("err.bulk.too_many", len(req.IDs), store.BulkMax))
		return
	}
	for _, v := range req.IDs {
		id, err := a.svc.Ref(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		req.TaskBulkDTO.IDs = append(req.TaskBulkDTO.IDs, id)
	}
	if wantShort(r) {
		out, err := view.ShortBulk(r.Context(), a.store, req.TaskBulkDTO, func() (*store.BulkResult, error) { return a.svc.Tasks().BulkEdit(r.Context(), req.TaskBulkDTO) })
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out, err := a.svc.Tasks().BulkEdit(r.Context(), req.TaskBulkDTO)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, service.NewBulkResultDTO(out))
}

func (a *app) apiSummary(w http.ResponseWriter, r *http.Request) {
	s, err := a.svc.Tasks().Summary(r.Context(), truthy(r.URL.Query().Get("archived_projects")))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		*service.SummaryDTO
		Backup *store.BackupStatus `json:"backup,omitempty"`
	}{service.NewSummaryDTO(s), a.backups.Status().In(apiLang(r))})
}

// POST /api/v1/admin/backup — снимок базы сейчас, не дожидаясь суточного.
// Отвечает статусом снимка: 200 — записан и проверен, 500 — нет (причина в error).
func (a *app) apiBackup(w http.ResponseWriter, r *http.Request) {
	if err := service.RequireAdmin(r.Context()); err != nil {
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
	writeJSON(w, code, s.In(apiLang(r)))
}

// GET /api/meta — словари для клиентов: процессы, категории, типы связей,
// шкала оценок, проекты и метки.
func (a *app) apiMeta(w http.ResponseWriter, r *http.Request) {
	m, err := view.Meta(r.Context(), a.store, a.svc, truthy(r.URL.Query().Get("include_archived")), langOf(r))
	reply(w, r, http.StatusOK, m, err)
}
