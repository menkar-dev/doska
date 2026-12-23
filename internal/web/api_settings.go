package web

// REST настроек: проекты, процессы, метки, статусы и журнал настроек.
// Права те же, что у остального /api: токен.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func (a *app) routesSettings(mux *router) {
	mux.api("GET /demo", a.apiDemo)
	mux.api("POST /demo", a.apiDemoInstall)
	mux.api("DELETE /demo", a.apiDemoRemove)
	mux.api("GET /projects", a.apiProjects)
	mux.api("POST /projects", a.apiProjectCreate)
	mux.api("PATCH /projects/{key}", a.apiProjectUpdate)
	mux.api("DELETE /projects/{key}", a.apiProjectDelete)
	mux.api("POST /projects/{key}/archive", a.apiProjectArchive)
	mux.api("POST /projects/{key}/unarchive", a.apiProjectUnarchive)
	mux.api("GET /projects/{key}/workflow", a.apiProjectWorkflow)
	mux.api("POST /projects/{key}/workflow", a.apiProjectSetWorkflow)
	mux.api("GET /projects/{key}/checklists", a.apiChecklists)
	mux.api("PUT /projects/{key}/checklists", a.apiChecklistsSet)
	mux.api("GET /projects/{key}/board", a.apiBoardSettings)
	mux.api("PUT /projects/{key}/board", a.apiBoardSettingsSet)

	mux.api("GET /workflows", a.apiWorkflows)
	mux.api("POST /workflows", a.apiWorkflowCreate)
	mux.api("GET /workflows/{id}", a.apiWorkflowGet)
	mux.api("PUT /workflows/{id}", a.apiWorkflowSave)
	mux.api("DELETE /workflows/{id}", a.apiWorkflowDelete)
	mux.api("GET /statuses", a.apiStatuses)

	mux.api("GET /labels", a.apiLabels)
	mux.api("POST /labels", a.apiLabelCreate)
	mux.api("PATCH /labels/{key}", a.apiLabelUpdate)
	mux.api("POST /labels/{key}/merge", a.apiLabelMerge)
	mux.api("DELETE /labels/{key}", a.apiLabelDelete)

	mux.api("GET /audit", a.apiAudit)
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
	flag := func(x *service.ProjectDTO) string {
		if x.Archived {
			return "1"
		}
		return "0"
	}
	ss := newSorts("key", func(x *service.ProjectDTO) []string { return []string{flag(x), x.Key} }).
		add("-key", func(x *service.ProjectDTO) []string { return []string{flag(x), ksd(x.Key)} }).
		add("name", func(x *service.ProjectDTO) []string { return []string{flag(x), ks(x.Name)} }).
		add("-name", func(x *service.ProjectDTO) []string { return []string{flag(x), ksd(ks(x.Name))} })
	listPage(w, r, ss, func(x *service.ProjectDTO) string { return x.Key },
		func() ([]*service.ProjectDTO, error) {
			return a.svc.Projects().List(r.Context(), truthy(r.URL.Query().Get("include_archived")))
		}, nil)
}

func (a *app) apiProjectCreate(w http.ResponseWriter, r *http.Request) {
	var in service.ProjectInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Projects().Create(r.Context(), in)
	reply(w, r, http.StatusCreated, p, err)
}

func (a *app) apiProjectUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.ProjectInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Projects().Update(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, p, err)
}

// Демо-проект — только администратору и только по REST: в MCP его нет, как и удаления проектов.
func (a *app) apiDemo(w http.ResponseWriter, r *http.Request) {
	d, err := a.svc.Demo().State(r.Context())
	reply(w, r, http.StatusOK, d, err)
}

func (a *app) apiDemoInstall(w http.ResponseWriter, r *http.Request) {
	d, err := a.svc.Demo().Install(r.Context())
	reply(w, r, http.StatusCreated, d, err)
}

func (a *app) apiDemoRemove(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("confirm"))
	err := a.svc.Demo().Remove(r.Context(), n)
	reply(w, r, http.StatusOK, service.DemoDTO{}, err)
}

// DELETE /api/projects/{key}?delete_tasks=N&author= — с задачами только при
// N, равном их числу (иначе 409 с перечнем). Перед удалением — снимок базы.
func (a *app) apiProjectDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("delete_tasks"))
	err := a.svc.Projects().Delete(r.Context(), r.PathValue("key"), n, q.Get("author"))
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
	p, err := a.svc.Projects().Archive(r.Context(), r.PathValue("key"), in.Confirm, in.Author)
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
	p, err := a.svc.Projects().Unarchive(r.Context(), r.PathValue("key"), in.Author)
	reply(w, r, http.StatusOK, p, err)
}

func (a *app) apiProjectWorkflow(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "-" { // задачи без проекта
		key = ""
	}
	wf, err := a.svc.Workflows().ForProject(r.Context(), key)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

// POST /api/projects/{key}/workflow {"workflow_id", "mapping", "dry_run"} —
// dry_run: предпросмотр, сколько карточек куда поедет; иначе применить.
func (a *app) apiProjectSetWorkflow(w http.ResponseWriter, r *http.Request) {
	var in service.ProjectWorkflowInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	plan, err := a.svc.Workflows().SetProject(r.Context(), r.PathValue("key"), in)
	replyPlan(w, r, plan, err)
}

// replyPlan — план и при отказе: клиенту нужен и текст ошибки, и что предлагалось.
func replyPlan(w http.ResponseWriter, r *http.Request, plan *service.WorkflowPlanDTO, err error) {
	if err != nil && plan != nil {
		logFailure(r, i18n.ErrCode(err), err)
		writeJSON(w, i18n.ErrCode(err), map[string]any{"error": i18n.ErrText(apiLang(r), err), "code": i18n.ErrKey(err), "plan": plan})
		return
	}
	reply(w, r, http.StatusOK, plan, err)
}

func (a *app) apiWorkflows(w http.ResponseWriter, r *http.Request) {
	ss := newSorts[service.WorkflowView]("order", nil).
		add("name", func(x service.WorkflowView) []string { return []string{ks(x.Name)} }).
		add("-name", func(x service.WorkflowView) []string { return []string{ksd(ks(x.Name))} }).
		add("id", func(x service.WorkflowView) []string { return nil })
	listPage(w, r, ss, func(x service.WorkflowView) string { return itoa(x.ID) }, func() ([]service.WorkflowView, error) {
		return a.svc.Workflows().Views(r.Context())
	}, nil)
}

func (a *app) apiWorkflowCreate(w http.ResponseWriter, r *http.Request) {
	var in service.WorkflowInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	wf, err := a.svc.Workflows().Create(r.Context(), in)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, wf)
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
	v, err := a.svc.Workflows().Get(r.Context(), id)
	reply(w, r, http.StatusOK, v, err)
}

// PUT /api/workflows/{id} — процесс целиком (name, statuses, transitions);
// mapping — куда карточки удаляемых статусов; dry_run — только предпросмотр; if_seen — процесс, каким его открыли.
func (a *app) apiWorkflowSave(w http.ResponseWriter, r *http.Request) {
	id, err := wfID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.WorkflowInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	plan, err := a.svc.Workflows().Save(r.Context(), id, in)
	replyPlan(w, r, plan, err)
}

func (a *app) apiWorkflowDelete(w http.ResponseWriter, r *http.Request) {
	id, err := wfID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.svc.Workflows().Delete(r.Context(), id, r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, map[string]any{"deleted": id}, err)
}

// GET /api/statuses?project= — статусы процесса проекта; без проекта — все
// статусы всех процессов.
func (a *app) apiStatuses(w http.ResponseWriter, r *http.Request) {
	if p, ok := r.URL.Query()["project"]; ok {
		wf, err := a.svc.Workflows().ForProject(r.Context(), strings.Join(p, ""))
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"workflow": wf.Name, "statuses": wf.Statuses, "allowed": wf.Allowed})
		return
	}
	ss := newSorts[service.StatusInfo]("order", nil).
		add("key", func(x service.StatusInfo) []string { return []string{ks(x.Key)} }).
		add("-key", func(x service.StatusInfo) []string { return []string{ksd(x.Key)} })
	listPage(w, r, ss, func(x service.StatusInfo) string { return x.Key + "\x1f" + x.Category },
		func() ([]service.StatusInfo, error) { return a.svc.Workflows().AllStatuses(r.Context()) }, nil)
}

func (a *app) apiLabels(w http.ResponseWriter, r *http.Request) {
	ss := newSorts("key", func(x *service.LabelDTO) []string { return []string{ks(x.Key)} }).
		add("-key", func(x *service.LabelDTO) []string { return []string{ksd(x.Key)} }).
		add("name", func(x *service.LabelDTO) []string { return []string{ks(x.Name)} }).
		add("-usage", func(x *service.LabelDTO) []string { return []string{knd(int64(x.Usage))} })
	listPage(w, r, ss, func(x *service.LabelDTO) string { return x.Key },
		func() ([]*service.LabelDTO, error) { return a.svc.Labels().List(r.Context()) }, nil)
}

func (a *app) apiLabelCreate(w http.ResponseWriter, r *http.Request) {
	var in service.LabelInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	l, err := a.svc.Labels().Create(r.Context(), in)
	reply(w, r, http.StatusCreated, l, err)
}

func (a *app) apiLabelUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.LabelInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	l, err := a.svc.Labels().Update(r.Context(), r.PathValue("key"), in)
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
	l, err := a.svc.Labels().Merge(r.Context(), r.PathValue("key"), in.Into, in.Author)
	reply(w, r, http.StatusOK, l, err)
}

// DELETE /api/labels/{key}?confirm=N&author= — с задач метка снимается
// только при N, равном их числу (иначе 409 и count).
func (a *app) apiLabelDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("confirm"))
	skipped, err := a.svc.Labels().Delete(r.Context(), r.PathValue("key"), n, q.Get("author"))
	out := map[string]any{"deleted": r.PathValue("key"), "skipped_archived": skipped}
	if skipped > 0 {
		out["deleted"], out["kept_for_archived"] = "", true
	}
	reply(w, r, http.StatusOK, out, err)
}

func (a *app) apiAudit(w http.ResponseWriter, r *http.Request) {
	pr, err := parsePage(r.URL.Query(), idPaging, queryKey(r))
	var after int64
	if err == nil {
		after, err = pr.numAfter()
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Audit().Page(r.Context(), after, !pr.Desc(), pr.Limit)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var last int64
	if len(p.Entries) > 0 {
		last = p.Entries[len(p.Entries)-1].ID
	}
	writeJSON(w, http.StatusOK, pr.EnvelopeTotal(p.Entries, p.More, &p.Total, last))
}

// GET /api/projects/{key}/checklists — настройка DoR/DoD проекта: переключатель и режим. Пункты — в задачах.
func (a *app) apiChecklists(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Projects().Checklists(r.Context(), r.PathValue("key"))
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
	in := map[string]service.ChecklistCfgDTO{}
	for k, b := range raw {
		var c service.ChecklistCfgDTO
		if err := store.StrictUnmarshal(b, &c); err != nil {
			writeErr(w, r, i18n.Invalid("err.settings.field", k, i18n.Nested(err)))
			return
		}
		in[k] = c
	}
	v, err := a.svc.Projects().SetChecklists(r.Context(), r.PathValue("key"), in, author)
	reply(w, r, http.StatusOK, v, err)
}

// GET /api/projects/{key}/board — настройка доски проекта: {"show_backlog": bool, "collapse_groups": bool}; по умолчанию true и false.
func (a *app) apiBoardSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Projects().BoardSettings(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

// PUT /api/projects/{key}/board {"show_backlog"?, "collapse_groups"?, "author"}: заданные поля меняются, остальные как были.
func (a *app) apiBoardSettingsSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ShowBacklog    *bool  `json:"show_backlog"`
		CollapseGroups *bool  `json:"collapse_groups"`
		Author         string `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Projects().SetBoardSettings(r.Context(), r.PathValue("key"), in.ShowBacklog, in.CollapseGroups, in.Author)
	reply(w, r, http.StatusOK, v, err)
}

// GET /api/fields — реестр полей (пока только системные), в порядке объявления в реестре.
// preliminary: форма изменится с кастомными полями.
func (a *app) apiFields(w http.ResponseWriter, r *http.Request) {
	ss := newSorts[jql.ApiField]("order", nil).
		add("key", func(x jql.ApiField) []string { return []string{ks(x.JQL)} }).
		add("-key", func(x jql.ApiField) []string { return []string{ksd(x.JQL)} })
	listPage(w, r, ss, func(x jql.ApiField) string { return x.JQL },
		func() ([]jql.ApiField, error) { return jql.RegistryJSON(), nil },
		func(env pageOf) any {
			return struct {
				pageOf
				Preliminary bool `json:"preliminary"`
			}{env, true}
		})
}
