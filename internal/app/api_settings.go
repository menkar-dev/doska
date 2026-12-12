package app

// REST настроек: проекты, процессы, метки, статусы и журнал настроек.
// Права те же, что у остального /api: токен.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func (a *app) routesSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects", a.apiProjects)
	mux.HandleFunc("POST /api/projects", a.apiProjectCreate)
	mux.HandleFunc("PATCH /api/projects/{key}", a.apiProjectUpdate)
	mux.HandleFunc("DELETE /api/projects/{key}", a.apiProjectDelete)
	mux.HandleFunc("POST /api/projects/{key}/archive", a.apiProjectArchive)
	mux.HandleFunc("POST /api/projects/{key}/unarchive", a.apiProjectUnarchive)
	mux.HandleFunc("GET /api/projects/{key}/workflow", a.apiProjectWorkflow)
	mux.HandleFunc("POST /api/projects/{key}/workflow", a.apiProjectSetWorkflow)
	mux.HandleFunc("GET /api/projects/{key}/checklists", a.apiChecklists)
	mux.HandleFunc("PUT /api/projects/{key}/checklists", a.apiChecklistsSet)
	mux.HandleFunc("GET /api/projects/{key}/board", a.apiBoardSettings)
	mux.HandleFunc("PUT /api/projects/{key}/board", a.apiBoardSettingsSet)

	mux.HandleFunc("GET /api/workflows", a.apiWorkflows)
	mux.HandleFunc("POST /api/workflows", a.apiWorkflowCreate)
	mux.HandleFunc("GET /api/workflows/{id}", a.apiWorkflowGet)
	mux.HandleFunc("PUT /api/workflows/{id}", a.apiWorkflowSave)
	mux.HandleFunc("DELETE /api/workflows/{id}", a.apiWorkflowDelete)
	mux.HandleFunc("GET /api/statuses", a.apiStatuses)

	mux.HandleFunc("GET /api/labels", a.apiLabels)
	mux.HandleFunc("POST /api/labels", a.apiLabelCreate)
	mux.HandleFunc("PATCH /api/labels/{key}", a.apiLabelUpdate)
	mux.HandleFunc("POST /api/labels/{key}/merge", a.apiLabelMerge)
	mux.HandleFunc("DELETE /api/labels/{key}", a.apiLabelDelete)

	mux.HandleFunc("GET /api/audit", a.apiAudit)
}

// reply — общий хвост обработчиков: ошибка или JSON.
func reply(w http.ResponseWriter, r *http.Request, code int, v any, err error) {
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, code, v)
}

func (a *app) apiProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := a.store.Projects(r.Context(), truthy(r.URL.Query().Get("include_archived")))
	reply(w, r, http.StatusOK, map[string]any{"projects": ps}, err)
}

func (a *app) apiProjectCreate(w http.ResponseWriter, r *http.Request) {
	var in store.ProjectInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.store.CreateProject(r.Context(), in)
	reply(w, r, http.StatusCreated, p, err)
}

func (a *app) apiProjectUpdate(w http.ResponseWriter, r *http.Request) {
	var in store.ProjectInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.store.UpdateProject(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, p, err)
}

// DELETE /api/projects/{key}?delete_tasks=N&author= — с задачами только при
// N, равном их числу (иначе 409 с перечнем). Перед удалением — снимок базы.
func (a *app) apiProjectDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("delete_tasks"))
	err := a.store.DeleteProject(r.Context(), r.PathValue("key"), n, q.Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": r.PathValue("key")}, err)
}

func (a *app) apiProjectArchive(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool   `json:"confirm"`
		Author  string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.store.ArchiveProject(r.Context(), r.PathValue("key"), in.Confirm, in.Author)
	reply(w, r, http.StatusOK, p, err)
}

func (a *app) apiProjectUnarchive(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Author string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.store.UnarchiveProject(r.Context(), r.PathValue("key"), in.Author)
	reply(w, r, http.StatusOK, p, err)
}

// workflowView — процесс с картой «откуда куда можно» для клиентов.
type workflowView struct {
	*workflow.Workflow
	Allowed    map[string][]string `json:"allowed"`
	Free       bool                `json:"free"`
	Categories []map[string]string `json:"categories"`
	// Counts — карточек в каждом статусе (по всем проектам процесса); только у одного процесса.
	Counts map[string]int `json:"counts,omitempty"`
	// ArchivedCounts — то же в архивных проектах: их карточки миграция не трогает.
	ArchivedCounts map[string]int `json:"archived_counts,omitempty"`
}

func viewWorkflow(w *workflow.Workflow) workflowView {
	return workflowView{Workflow: w, Allowed: w.AllowedMap(), Free: w.Free(), Categories: workflow.CategoryViews(i18n.DefaultLng)}
}

func (a *app) apiProjectWorkflow(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "-" { // задачи без проекта
		key = ""
	}
	wf, err := a.store.WorkflowOf(r.Context(), key)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewWorkflow(wf))
}

// POST /api/projects/{key}/workflow {"workflow_id", "mapping", "dry_run"} —
// dry_run: предпросмотр, сколько карточек куда поедет; иначе применить.
func (a *app) apiProjectSetWorkflow(w http.ResponseWriter, r *http.Request) {
	var in store.ProjectWorkflowInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	plan, err := a.store.SetProjectWorkflow(r.Context(), r.PathValue("key"), in)
	replyPlan(w, r, plan, err)
}

// replyPlan — план и при отказе: клиенту нужен и текст ошибки, и что предлагалось.
func replyPlan(w http.ResponseWriter, r *http.Request, plan *store.Plan, err error) {
	if err != nil && plan != nil {
		writeJSON(w, errCode(err), map[string]any{"error": i18n.ErrText(apiLang(r), err), "code": i18n.ErrKey(err), "plan": plan})
		return
	}
	reply(w, r, http.StatusOK, plan, err)
}

func (a *app) apiWorkflows(w http.ResponseWriter, r *http.Request) {
	wfs, err := a.store.Workflows(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := make([]workflowView, len(wfs))
	for i, wf := range wfs {
		out[i] = viewWorkflow(wf)
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": out})
}

func (a *app) apiWorkflowCreate(w http.ResponseWriter, r *http.Request) {
	var in store.WorkflowInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	wf, err := a.store.CreateWorkflow(r.Context(), in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, viewWorkflow(wf))
}

func wfID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, i18n.Invalid("err.settings.workflow_number", r.PathValue("id"))
	}
	return id, nil
}

func (a *app) apiWorkflowGet(w http.ResponseWriter, r *http.Request) {
	id, err := wfID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	wf, err := a.store.Workflow(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v := viewWorkflow(wf)
	if !store.IsAdmin(r.Context()) { // счётчики задач по статусам — по всей доске
		reply(w, r, http.StatusOK, v, nil)
		return
	}
	if v.Counts, err = store.StatusCounts(a.store.DB, id, false); err != nil {
		writeErr(w, r, err)
		return
	}
	if v.ArchivedCounts, err = store.StatusCounts(a.store.DB, id, true); err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /api/workflows/{id} — процесс целиком (name, statuses, transitions);
// mapping — куда карточки удаляемых статусов; dry_run — только предпросмотр.
func (a *app) apiWorkflowSave(w http.ResponseWriter, r *http.Request) {
	id, err := wfID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in store.WorkflowInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	plan, err := a.store.SaveWorkflow(r.Context(), id, in)
	replyPlan(w, r, plan, err)
}

func (a *app) apiWorkflowDelete(w http.ResponseWriter, r *http.Request) {
	id, err := wfID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.store.DeleteWorkflow(r.Context(), id, r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// GET /api/statuses?project= — статусы процесса проекта; без проекта — все
// статусы всех процессов.
func (a *app) apiStatuses(w http.ResponseWriter, r *http.Request) {
	if p, ok := r.URL.Query()["project"]; ok {
		wf, err := a.store.WorkflowOf(r.Context(), strings.Join(p, ""))
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"workflow": wf.Name, "statuses": wf.Statuses, "allowed": wf.AllowedMap()})
		return
	}
	all, err := a.store.AllStatuses(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"statuses": all}, err)
}

func (a *app) apiLabels(w http.ResponseWriter, r *http.Request) {
	ls, err := a.store.Labels(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"labels": ls}, err)
}

func (a *app) apiLabelCreate(w http.ResponseWriter, r *http.Request) {
	var in store.LabelInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	l, err := a.store.CreateLabel(r.Context(), in)
	reply(w, r, http.StatusCreated, l, err)
}

func (a *app) apiLabelUpdate(w http.ResponseWriter, r *http.Request) {
	var in store.LabelInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	l, err := a.store.UpdateLabel(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, l, err)
}

func (a *app) apiLabelMerge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Into   string `json:"into"`
		Author string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	l, err := a.store.MergeLabel(r.Context(), r.PathValue("key"), in.Into, in.Author)
	reply(w, r, http.StatusOK, l, err)
}

// DELETE /api/labels/{key}?confirm=N&author= — с задач метка снимается
// только при N, равном их числу (иначе 409 и count).
func (a *app) apiLabelDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("confirm"))
	skipped, err := a.store.DeleteLabel(r.Context(), r.PathValue("key"), n, q.Get("author"))
	out := map[string]any{"deleted": r.PathValue("key"), "skipped_archived": skipped}
	if skipped > 0 {
		out["deleted"], out["kept_for_archived"] = "", true
	}
	reply(w, r, http.StatusOK, out, err)
}

func (a *app) apiAudit(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	es, err := a.store.Audit(r.Context(), n)
	reply(w, r, http.StatusOK, map[string]any{"audit": es}, err)
}

// GET /api/projects/{key}/checklists — настройка DoR/DoD проекта: переключатель и режим. Пункты — в задачах.
func (a *app) apiChecklists(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Checklists(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

// PUT /api/projects/{key}/checklists {"cf_dor": {...}, "cf_dod": {...}, "author"} — заменяет
// перечисленные списки; неупомянутые не трогает.
func (a *app) apiChecklistsSet(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if err := readJSON(r, &raw); err != nil {
		writeErr(w, r, err)
		return
	}
	var author string
	if b, ok := raw["author"]; ok {
		if err := json.Unmarshal(b, &author); err != nil {
			writeErr(w, r, i18n.Invalid("err.settings.author_string"))
			return
		}
		delete(raw, "author")
	}
	in := map[string]store.ChecklistCfg{}
	for k, b := range raw {
		var c store.ChecklistCfg
		if err := store.StrictUnmarshal(b, &c); err != nil {
			writeErr(w, r, i18n.Invalid("err.settings.field", k, i18n.Nested(err)))
			return
		}
		in[k] = c
	}
	v, err := a.store.SetChecklists(r.Context(), r.PathValue("key"), in, author)
	reply(w, r, http.StatusOK, v, err)
}

// GET /api/projects/{key}/board — настройка доски проекта: {"show_backlog": bool}, по умолчанию true.
func (a *app) apiBoardSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.BoardSettings(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

// PUT /api/projects/{key}/board {"show_backlog": bool, "author"}.
func (a *app) apiBoardSettingsSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ShowBacklog *bool  `json:"show_backlog"`
		Author      string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.ShowBacklog == nil {
		writeErr(w, r, i18n.Invalid("err.settings.show_backlog"))
		return
	}
	v, err := a.store.SetBoardSettings(r.Context(), r.PathValue("key"), store.BoardCfg{ShowBacklog: *in.ShowBacklog}, in.Author)
	reply(w, r, http.StatusOK, v, err)
}
