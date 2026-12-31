package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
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
	mux.api("PUT /projects/{key}/mode", a.apiProjectMode)
	mux.api("POST /projects/{key}/columns", a.apiColumnAdd)
	mux.api("PATCH /projects/{key}/columns/{status}", a.apiColumnUpdate)
	mux.api("DELETE /projects/{key}/columns/{status}", a.apiColumnRemove)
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

// только администратору и только по REST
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

// с задачами только при delete_tasks, равном их числу (иначе 409)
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

// dry_run — only what would move and what the screen keeps and hides
func (a *app) apiProjectMode(w http.ResponseWriter, r *http.Request) {
	var in service.ModeInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Projects().SetMode(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, p, err)
}

func (a *app) apiColumnAdd(w http.ResponseWriter, r *http.Request) {
	var in service.ColumnInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	c, err := a.svc.Projects().AddColumn(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusCreated, c, err)
}

func (a *app) apiColumnUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.ColumnInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	c, err := a.svc.Projects().UpdateColumn(r.Context(), r.PathValue("key"), r.PathValue("status"), in)
	reply(w, r, http.StatusOK, c, err)
}

// to — where the cards of the removed column go
func (a *app) apiColumnRemove(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, err := a.svc.Projects().RemoveColumn(r.Context(), r.PathValue("key"), r.PathValue("status"), q.Get("to"), q.Get("author"))
	reply(w, r, http.StatusOK, c, err)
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

func (a *app) apiProjectSetWorkflow(w http.ResponseWriter, r *http.Request) {
	var in service.ProjectWorkflowInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	plan, err := a.svc.Workflows().SetProject(r.Context(), r.PathValue("key"), in)
	replyPlan(w, r, plan, err)
}

// план и при отказе: клиенту нужно и что предлагалось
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
		return a.svc.Workflows().Shared(r.Context())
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

// mapping — куда карточки удаляемых статусов; if_seen — процесс, каким его открыли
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

// без project — статусы всех процессов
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

// с задач метка снимается только при confirm, равном их числу (иначе 409 и count)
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

func (a *app) apiChecklists(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Projects().Checklists(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

// неупомянутые списки не трогает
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

func (a *app) apiBoardSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Projects().BoardSettings(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

// заданные поля меняются, остальные как были
func (a *app) apiBoardSettingsSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ShowBacklog    *bool `json:"show_backlog"`
		CollapseGroups *bool `json:"collapse_groups"`
		// absent — unchanged, null or [] — the default board
		Columns json.RawMessage `json:"columns"`
		Author  string          `json:"author"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	var columns *[]service.BoardColumnDTO
	if len(in.Columns) > 0 {
		columns = &[]service.BoardColumnDTO{}
		if err := json.Unmarshal(in.Columns, columns); err != nil {
			writeErr(w, r, i18n.Invalid("err.settings.columns_json"))
			return
		}
	}
	v, err := a.svc.Projects().SetBoardSettings(r.Context(), r.PathValue("key"), in.ShowBacklog, in.CollapseGroups, columns, in.Author)
	reply(w, r, http.StatusOK, v, err)
}

// preliminary: the shape of a system field may still change
func (a *app) apiFields(w http.ResponseWriter, r *http.Request) {
	ss := newSorts[jql.ApiField]("order", nil).
		add("key", func(x jql.ApiField) []string { return []string{ks(x.JQL)} }).
		add("-key", func(x jql.ApiField) []string { return []string{ksd(x.JQL)} })
	listPage(w, r, ss, func(x jql.ApiField) string { return x.JQL },
		func() ([]jql.ApiField, error) {
			return a.svc.Fields().Registry(r.Context(), r.URL.Query().Get("archived") == "1")
		},
		func(env pageOf) any {
			return struct {
				pageOf
				Preliminary bool `json:"preliminary"`
			}{env, true}
		})
}

func (a *app) apiFieldCreate(w http.ResponseWriter, r *http.Request) {
	var in service.FieldInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.svc.Fields().Create(r.Context(), in)
	reply(w, r, http.StatusCreated, f, err)
}

func (a *app) apiFieldUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.FieldInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	f, err := a.svc.Fields().Update(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, f, err)
}

func (a *app) apiFieldOrder(w http.ResponseWriter, r *http.Request) {
	var in service.FieldOrderDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, map[string]any{"keys": in.Keys}, a.svc.Fields().Order(r.Context(), in))
}

// apiFieldArchive archives the field; with forever=1 it deletes an archived one.
func (a *app) apiFieldArchive(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key, author, forever := r.PathValue("key"), q.Get("author"), q.Get("forever")
	if forever != "" && forever != "0" && forever != "1" {
		writeErr(w, r, i18n.Invalid("err.field.forever", forever))
		return
	}
	if forever == "1" {
		var seen *issue.FieldTold
		if q.Has("type") || q.Has("issues") {
			n, err := strconv.Atoi(q.Get("issues"))
			if err != nil {
				writeErr(w, r, i18n.Invalid("err.field.seen"))
				return
			}
			seen = &issue.FieldTold{Type: q.Get("type"), Issues: n}
		}
		n, err := a.svc.Fields().Delete(r.Context(), key, author, seen)
		reply(w, r, http.StatusOK, map[string]any{"key": key, "issues": n}, err)
		return
	}
	f, err := a.svc.Fields().Archive(r.Context(), key, author)
	reply(w, r, http.StatusOK, f, err)
}

func (a *app) apiScreen(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, err := a.svc.Fields().Screen(r.Context(), q.Get("project"), q.Get("type"))
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiScreenSet(w http.ResponseWriter, r *http.Request) {
	var in service.ScreenInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	in.Project, in.Type = r.URL.Query().Get("project"), r.URL.Query().Get("type")
	v, err := a.svc.Fields().SetScreen(r.Context(), in)
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiTypes(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Types().List(r.Context())
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiTypeCreate(w http.ResponseWriter, r *http.Request) {
	var in service.IssueTypeInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	t, err := a.svc.Types().Create(r.Context(), in)
	reply(w, r, http.StatusCreated, t, err)
}

func (a *app) apiTypeUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.IssueTypeInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	t, err := a.svc.Types().Update(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, t, err)
}

func (a *app) apiTypeOrder(w http.ResponseWriter, r *http.Request) {
	var in service.TypeOrderDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, map[string]any{"keys": in.Keys}, a.svc.Types().Order(r.Context(), in))
}

func (a *app) apiTypeDelete(w http.ResponseWriter, r *http.Request) {
	err := a.svc.Types().Delete(r.Context(), r.PathValue("key"), r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, okReply, err)
}

func (a *app) apiProjectTypes(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Types().Project(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiProjectTypesSet(w http.ResponseWriter, r *http.Request) {
	var in service.ProjectTypesInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Types().SetProject(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, v, err)
}
