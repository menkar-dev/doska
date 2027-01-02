package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

//go:embed web
var webFS embed.FS

var funcs = template.FuncMap{
	"version":    func() string { return view.Version },
	"catLabel":   workflow.CategoryLabel,
	"bulkPanel":  jql.BulkPanelFields,
	"neg":        func(n int) int { return -n },
	"sub":        func(a, b int) int { return a - b },
	"shortTitle": store.ShortTitle,
	"fh":         func(h float64) string { return strconv.FormatFloat(h, 'f', -1, 64) },
	"ago":        jql.Ago,
	"today":      func() string { return time.Now().Format(store.DateLayout) },
	"deref64": func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return *p
	},
	"deref": func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	},
	"md":        renderMarkdown,
	"taskURL":   taskURL,
	"shortDate": shortDate,
	"initials":  initials,
	"fsize":     store.HumanSize,
	"f1":        func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) },
	"relbar":    view.RelBarSVG,
	"hashes":    store.HashList,
	"join":      strings.Join,
	"pts": func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	},
	"num": func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	},
	"hours": func(h *float64) string {
		if h == nil {
			return ""
		}
		return strconv.FormatFloat(*h, 'f', -1, 64)
	},
	"score": func(f *float64) string {
		if f == nil {
			return ""
		}
		return strconv.FormatFloat(*f, 'f', 2, 64)
	},
	"when": func(stamp string) string {
		t, err := time.Parse(store.TimeLayout, stamp)
		if err != nil {
			return stamp
		}
		return t.In(time.Local).Format("02.01.2006 15:04")
	},
	"date": func(d string) string {
		t, err := time.Parse(store.DateLayout, d)
		if err != nil {
			return d
		}
		return t.Format("02.01.2006")
	},
	"pct": func(a, b int) int {
		if b == 0 {
			return 0
		}
		return a * 100 / b
	},
	"eqi":       func(a *int, b int) bool { return a != nil && *a == b },
	"filterJQL": filterJQL,
	"seq": func(n int) []int {
		s := make([]int, n)
		for i := range s {
			s[i] = i + 1
		}
		return s
	},
	"list":     func(v ...any) []any { return v },
	"inc":      func(n int) int { return n + 1 },
	"groupURL": groupURL,
	"jqlTokens": func(q string) (string, error) {
		b, err := json.Marshal(jql.Tokens(q))
		return string(b), err
	},
	"groupSummary": func(gs []*listGroup) []int {
		n, p := groupSummary(gs)
		return []int{n, p}
	},
	"pick": func(t *store.Task, quick *service.SprintDTO, chip bool) sprintPick {
		return sprintPick{T: t, Quick: quick, Chip: chip}
	},
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
}

type pages struct {
	errpage                                                                                                                                                                                               *template.Template
	board, backlog, task, settings, settingsWS, usage, imports, users, permissions, account, releases, sprints, sprintHist, search, reports, dashboard, status, inbox, activity, roadmap, plan, extension *template.Template
}

// A *Task, a Ref, or a number with an optional key.
func taskURL(v any, key ...string) string {
	switch x := v.(type) {
	case interface{ URL() string }:
		return x.URL()
	case int64:
		k := ""
		if len(key) > 0 {
			k = key[0]
		}
		return store.TaskHref(x, k)
	}
	return "/browse/"
}

func storeFuncs(st *store.Store) template.FuncMap {
	return storeFuncsCtx(context.Background(), st, i18n.LangEN)
}

// Links to invisible issues stay plain text.
func storeFuncsCtx(ctx context.Context, st *store.Store, lang string) template.FuncMap {
	refs := &mdRefs{
		key: func(id int64) (string, string, bool) {
			if st.CanSeeTask(ctx, id) != nil {
				return "", "", false
			}
			k, t, ok := st.Info(ctx, id)
			return k, t, ok
		},
		prefix: func(p string) bool {
			return st.PrefixKnown(ctx, p)
		},
		checked:   i18n.Tr(lang, "iss.box_on"),
		unchecked: i18n.Tr(lang, "iss.box_off"),
	}
	return template.FuncMap{
		"md": func(s string) template.HTML { return renderMarkdownRefs(s, refs) },
		"taskRef": func(id int64) template.HTML {
			key, title, ok := st.Info(ctx, id)
			if !ok || st.CanSeeTask(ctx, id) != nil {
				return template.HTML("#" + strconv.FormatInt(id, 10))
			}
			text := key
			if text == "" {
				text = "#" + strconv.FormatInt(id, 10)
			}
			return template.HTML(`<a href="` + template.HTMLEscapeString(store.TaskHref(id, key)) + `" title="` +
				template.HTMLEscapeString(title) + `">` + template.HTMLEscapeString(text+" "+store.ShortTitle(title)) + `</a>`)
		},
	}
}

// A language has its own set, since functions are bound in it. Only the default one is built at start.
func loadPages(st *store.Store) (map[string]func() *pages, error) {
	first, err := loadPagesLang(st, i18n.DefaultLng)
	if err != nil {
		return nil, err
	}
	out := map[string]func() *pages{}
	for _, l := range i18n.Langs {
		out[l] = sync.OnceValue(func() *pages {
			p, err := loadPagesLang(st, l)
			if err != nil {
				panic(err)
			}
			return p
		})
	}
	out[i18n.DefaultLng] = func() *pages { return first }
	return out, nil
}

func (a *app) pg(r *http.Request) *pages { return a.pages[langOf(r)]() }

func loadPagesLang(st *store.Store, lang string) (*pages, error) {
	base, err := template.New("").Funcs(funcs).Funcs(storeFuncs(st)).Funcs(langFuncs(lang, nil)).Funcs(typeFuncs(lang, issue.StandardTypes)).Funcs((*app)(nil).rightFuncs(context.Background())).ParseFS(webFS, "web/brand.html", "web/layout.html")
	if err != nil {
		return nil, err
	}
	one := func(name string, extra ...string) (*template.Template, error) {
		c, err := base.Clone()
		if err != nil {
			return nil, err
		}
		files := []string{}
		for _, f := range append(extra, name) {
			files = append(files, "web/"+f)
		}
		return c.ParseFS(webFS, files...)
	}
	var p pages
	if p.board, err = one("board.html", "board_simple.html", "board_card.html", "launch.html", "git.html"); err != nil {
		return nil, err
	}
	if p.backlog, err = one("backlog.html"); err != nil {
		return nil, err
	}
	if p.task, err = one("task.html", "settings_common.html", "launch.html", "git.html"); err != nil {
		return nil, err
	}
	if p.settings, err = one("settings_project.html", "settings_common.html", "settings_people.html", "launch.html", "git.html", "extensions.html"); err != nil {
		return nil, err
	}
	if p.settingsWS, err = one("settings_workspace.html", "settings_common.html", "git.html", "extensions.html"); err != nil {
		return nil, err
	}
	if p.extension, err = one("extension.html", "settings_common.html", "extensions.html"); err != nil {
		return nil, err
	}
	if p.usage, err = one("usage.html", "settings_common.html"); err != nil {
		return nil, err
	}
	if p.imports, err = one("settings_import.html", "settings_common.html"); err != nil {
		return nil, err
	}
	if p.users, err = one("users.html", "settings_common.html"); err != nil {
		return nil, err
	}
	if p.permissions, err = one("permissions.html", "settings_common.html"); err != nil {
		return nil, err
	}
	if p.account, err = one("account.html", "settings_common.html"); err != nil {
		return nil, err
	}
	if p.releases, err = one("releases.html"); err != nil {
		return nil, err
	}
	if p.sprints, err = one("sprints.html"); err != nil {
		return nil, err
	}
	if p.sprintHist, err = one("sprint_closed.html"); err != nil {
		return nil, err
	}
	if p.plan, err = one("sprint_plan.html"); err != nil {
		return nil, err
	}
	if p.search, err = one("search.html"); err != nil {
		return nil, err
	}
	if p.reports, err = one("reports.html"); err != nil {
		return nil, err
	}
	if p.dashboard, err = one("dashboard.html"); err != nil {
		return nil, err
	}
	if p.status, err = one("status.html"); err != nil {
		return nil, err
	}
	if p.inbox, err = one("inbox.html"); err != nil {
		return nil, err
	}
	if p.activity, err = one("activity.html"); err != nil {
		return nil, err
	}
	if p.errpage, err = one("error.html"); err != nil {
		return nil, err
	}
	if p.roadmap, err = one("roadmap.html"); err != nil {
		return nil, err
	}
	return &p, nil
}

type fieldMemoMux struct{ Mux }

func (m fieldMemoMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		h(w, r.WithContext(store.WithFieldMemo(r.Context())))
	})
}

func (a *app) routesUI(mux Mux) {
	static, _ := fs.Sub(webFS, "web/static")
	// Embedded files carry no date or ETag, so without no-cache the browser keeps stale JS.
	files := http.StripPrefix("/static/", http.FileServerFS(static))
	mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") { // no directory listing
			http.NotFound(w, r)
			return
		}
		cache := "no-cache"
		if r.URL.RawQuery != "" && r.URL.RequestURI() == editorScript { // The address of the editor script changes with its content.
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		files.ServeHTTP(w, r)
	}))
	mux = fieldMemoMux{mux}
	mux.HandleFunc("GET /{$}", a.pageBoard)
	mux.HandleFunc("GET /backlog", a.pageBacklog)
	mux.HandleFunc("GET /browse/{key}", a.pageBrowse)
	mux.HandleFunc("GET /browse/{key}/diff/{entry}/{n}", a.pageDiff)
	mux.HandleFunc("GET /t/{key}", a.pageLegacyTask)
	mux.HandleFunc("GET /settings", a.pageSettings)
	mux.HandleFunc("GET /settings/projects/{key}", a.pageSettingsProject)
	mux.HandleFunc("GET /settings/workspace", a.pageSettingsWorkspace)
	mux.HandleFunc("GET /settings/extensions/{id}", a.pageExtension)
	mux.HandleFunc("GET /settings/new-rule", a.pageNewRule)
	mux.HandleFunc("GET /settings/import", a.pageImport)
	mux.HandleFunc("GET /settings/users", a.pageUsers)
	mux.HandleFunc("GET /settings/permissions", a.pagePermissions)
	mux.HandleFunc("GET /settings/usage", a.pageUsage)
	mux.HandleFunc("GET /account", a.pageAccount)
	mux.HandleFunc("GET /releases", a.pageReleases)
	mux.HandleFunc("GET /sprints", a.pageSprints)
	mux.HandleFunc("GET /sprints/plan", a.pagePlan)
	mux.HandleFunc("GET /sprints/{id}", a.pageSprintHistory)
	mux.HandleFunc("GET /search", a.pageSearch)
	mux.HandleFunc("GET /reports", a.pageReports)
	mux.HandleFunc("GET /dashboard", a.pageDashboard)
	mux.HandleFunc("GET /status", a.pageStatus)
	mux.HandleFunc("GET /inbox", a.pageInbox)
	mux.HandleFunc("GET /activity", a.pageActivity)
	mux.HandleFunc("GET /roadmap", a.pageRoadmap)
}

// The first project that is not archived by default.
func (a *app) pageRoadmap(w http.ResponseWriter, r *http.Request) {
	c := a.common(r, "roadmap", "title.roadmap")
	want := r.URL.Query().Get("project")
	if want == "" && len(c.Projects) > 0 {
		want = c.Projects[0].Key
	}
	var rm *service.RoadmapDTO
	if want != "" {
		var err error
		if rm, err = a.svc.Reports().Roadmap(r.Context(), want, truthy(r.URL.Query().Get("closed"))); err != nil {
			uiErr(w, r, err)
			return
		}
		c.Title = c.Tr("title.roadmap") + " · " + want
	}
	a.render(w, r, a.pg(r).roadmap, struct {
		common
		RM *service.RoadmapDTO
	}{c, rm})
}

func (a *app) pageActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	c := a.common(r, "activity", "title.activity")
	p, err := a.svc.Comments().Activity(r.Context(), service.ActivityQueryDTO{Project: q.Get("project"), Author: c.People.Resolve(q.Get("author"), c.Create.Assignees),
		Kind: q.Get("kind"), Before: before, Limit: 100})
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var next int64
	if p.More && len(p.Items) > 0 {
		next = p.Items[len(p.Items)-1].ID
	}
	a.render(w, r, a.pg(r).activity, struct {
		common
		Items []*service.ActivityDTO
		Next  int64
	}{c, p.Items, next})
}

// Without a login it is the owner.
func (a *app) pageInbox(w http.ResponseWriter, r *http.Request) {
	all := r.URL.Query().Get("all") != ""
	p, err := a.svc.Notifications().List(r.Context(), service.NotifyFilterDTO{UnreadOnly: !all, Limit: store.NotifyMax})
	if err != nil {
		uiErr(w, r, err)
		return
	}
	c := a.common(r, "inbox", "title.inbox")
	a.render(w, r, a.pg(r).inbox, struct {
		common
		Items []*service.NotificationDTO
		All   bool
	}{c, p.Items, all})
}

func (a *app) pageDashboard(w http.ResponseWriter, r *http.Request) {
	c := a.common(r, "dashboard", "title.dashboard")
	d, err := a.svc.Reports().Dashboard(r.Context(), c.People.Resolve(r.URL.Query().Get("assignee"), c.Create.Assignees))
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if d.Who != store.Owner() {
		c.Title = c.Tr("title.dashboard") + " · " + c.People.Name(d.Who)
	}
	a.render(w, r, a.pg(r).dashboard, struct {
		common
		Dash *service.DashboardDTO
	}{c, d})
}

func (a *app) pageStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rep, err := a.svc.Reports().Status(r.Context(), q.Get("project"), q.Get("label"))
	if err != nil {
		uiErr(w, r, err)
		return
	}
	a.render(w, r, a.pg(r).status, struct {
		common
		R *service.StatusReportDTO
	}{a.common(r, "status", "title.status"), rep})
}

func (a *app) pageReports(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	c := a.common(r, "reports", "title.reports")
	var proj *service.ProjectDTO
	want := q.Get("project")
	for _, p := range c.Projects {
		if p.Key == want || (want == "" && proj == nil) {
			proj = p
		}
	}
	if proj == nil && want != "" {
		if p, err := a.svc.Projects().Get(ctx, want); err == nil {
			proj = p
		}
	}
	days, err := intParam(q.Get("days"), "days")
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if days == 0 {
		days = 30
	}
	unit := q.Get("unit")
	if unit != "points" {
		unit = "tasks"
	}
	data := struct {
		common
		Project    *service.ProjectDTO
		Sprints    []*service.SprintDTO
		Sprint     *service.SprintDTO
		Burn       template.HTML
		Carried    *service.CarriedOverDTO // of a closed sprint
		Velocity   *service.VelocityDTO
		VelChart   template.HTML
		FlowChart  template.HTML
		FlowApprox bool
		FlowCats   []struct{ Key, Label string }
		Days       int
		DayOptions []int
		Unit       string
		Releases   []service.ReleaseProgressDTO
	}{common: c, Project: proj, Days: days, DayOptions: []int{14, 30, 90, 180}, Unit: unit}
	for _, k := range service.FlowCats {
		data.FlowCats = append([]struct{ Key, Label string }{{k, view.FlowLabelUI(c.Lang, c.names(), k)}}, data.FlowCats...)
	}
	if proj != nil {
		data.Title = c.Tr("title.reports") + " · " + proj.Name
	}
	// Burndown and velocity do not depend on the project.
	if data.Sprints, err = a.svc.Sprints().List(ctx, true); err != nil {
		uiErr(w, r, err)
		return
	}
	pick := q.Get("sprint")
	demo := proj != nil && a.svc.Demo().Owns(ctx, proj.Key) && slices.ContainsFunc(data.Sprints, func(sp *service.SprintDTO) bool { return sp.Demo })
	for _, sp := range data.Sprints {
		switch {
		case pick != "" && strconv.FormatInt(sp.ID, 10) == pick:
			data.Sprint = sp
		case pick == "" && sp.State == "active" && sp.Demo == demo:
			data.Sprint = sp
		}
	}
	if data.Sprint == nil && pick == "" { // No sprint is running, so take the last closed one.
		for _, sp := range data.Sprints {
			if sp.State == "closed" && sp.Demo == demo && (data.Sprint == nil || sp.CompletedAt > data.Sprint.CompletedAt) {
				data.Sprint = sp
			}
		}
	}
	if data.Sprint != nil {
		bd, err := a.svc.Sprints().Burndown(ctx, data.Sprint.ID)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		data.Burn = view.BurndownSVGLang(c.Lang, bd)
		if data.Carried, err = a.svc.Sprints().CarriedOver(ctx, data.Sprint); err != nil {
			uiErr(w, r, err)
			return
		}
	}
	about := ""
	if proj != nil {
		about = proj.Key
	}
	if data.Velocity, err = a.svc.Reports().Velocity(ctx, 8, about); err != nil {
		uiErr(w, r, err)
		return
	}
	data.VelChart = view.VelocitySVGLang(c.Lang, data.Velocity)
	if proj != nil {
		flow, err := a.svc.Reports().Flow(ctx, proj.Key, days, unit)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		data.FlowChart = view.FlowSVGLang(c.Lang, flow, c.names())
		for _, d := range flow.Days {
			data.FlowApprox = data.FlowApprox || d.Approx
		}
		all, err := a.svc.Reports().Releases(ctx, proj.Key)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		released := 0
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].Version.Status == "released" {
				if released >= 3 {
					continue
				}
				released++
			}
			data.Releases = append([]service.ReleaseProgressDTO{all[i]}, data.Releases...)
		}
	}
	a.render(w, r, a.pg(r).reports, data)
}

func (a *app) pageSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := a.common(r, "search", "title.search")
	c.Scripts = []string{"/static/list.js", "/static/saved.js", "/static/groups.js"}
	q := r.URL.Query()
	data := struct {
		common
		JQL, Err               string
		Filter                 *service.FilterDTO
		Filters                []service.FilterDTO
		Counts                 map[int64]string
		Result                 *store.SearchResult
		FieldNames, OrderNames string
		Bulk                   []bulkOption
		Heads                  []jql.ListHead
		Group                  string
		Groups                 []*listGroup
		Problem                *jqlProblem
	}{common: c, JQL: q.Get("jql"), FieldNames: jql.JqlFieldNames, OrderNames: jql.JqlOrderNames, Bulk: a.bulkOptions(ctx, "", c.Lang)}
	gs := a.groupings(ctx)
	offer := a.offered(ctx, gs, c.Projects, jql.ChosenProjects(data.JQL)...)
	by := offer.choice(r, "search")
	var err error
	if data.Filters, err = a.svc.Filters().List(ctx); err != nil {
		uiErr(w, r, err)
		return
	}
	data.Counts = map[int64]string{} // empty: not counted, the panel shows no number
	for id, n := range a.svc.Filters().Counts(ctx, data.Filters, c.ShowArchived) {
		data.Counts[id] = strconv.Itoa(n)
	}
	if data.JQL != "" || q.Get("filter") != "" {
		saved, err := a.svc.Filters().Resolve(ctx, q.Get("filter"))
		var res *store.SearchResult
		if err == nil {
			res, err = a.store.Search(ctx, store.SearchInput{JQL: data.JQL, Filter: saved, ArchivedProjects: c.ShowArchived})
		}
		switch {
		case err == nil:
			data.Result, data.Filter, data.JQL = res, service.FilterOf(res.Filter), res.JQL
			data.Custom = inChosen(c.Custom, c.Projects, jql.ChosenProjects(res.JQL)...)
			data.Heads = jql.ListHeads(res.JQL, c.ShowArchived, listCols(data.Custom))
			offer = a.offered(ctx, gs, c.Projects, jql.ChosenProjects(res.JQL)...)
			by = offer.choice(r, "search")
			data.Groups = a.groupTasks(ctx, res.Tasks, by)
			if res.Filter != nil {
				data.Title = c.Tr("title.filter", res.Filter.Name)
			}
		case i18n.ErrCode(err) == http.StatusInternalServerError:
			uiErr(w, r, err)
			return
		default:
			query := data.JQL
			if saved != nil { // Keep the query of a broken filter in the field so it can be fixed.
				if f, gerr := a.svc.Filters().Get(ctx, q.Get("filter")); gerr == nil {
					query, data.JQL = f.JQL, f.JQL
				}
			}
			if data.Problem = a.jqlProblem(r, "jql", query); data.Problem == nil {
				data.Err = i18n.ErrText(langOf(r), err)
			}
		}
	}
	data.Group, data.GroupFields = by.mode(), offer.Listed()
	if data.Result != nil && len(data.Result.Tasks) == 0 {
		a.countEmptySearch(r)
	}
	a.render(w, r, a.pg(r).search, data)
}

type common struct {
	Nav             string
	Title           string // empty: TitleKey is used
	TitleKey        string
	Query           url.Values
	Bar             *topBar               // nil — the usual header
	Projects        []*service.ProjectDTO // archived ones only when shown
	Labels          []*service.LabelDTO
	PointScale      []int
	LinkTypes       any
	Types           issue.Types
	TopTypes        string // keys of the top and of the subtask level, for the scripts
	SubTypes        string
	TypeSets        map[string]issue.ProjectTypes // the narrowed sets of the projects the page lists
	SetsJSON        string
	Owner           string
	ShowArchived    bool
	Scripts         []string
	Versions        []*service.VersionDTO
	Sprints         []*service.SprintDTO
	Unread          int                // unread notifications of the owner
	Quick           *service.SprintDTO // the running sprint, else the nearest planned
	Lang            string
	URI             string
	Me              string // empty: no accounts (token or loopback)
	People          service.People
	IsAdmin         bool
	UsageOn         bool
	OwnerNoPw       bool // asks an admin to set a password
	Backup          *lateBackup
	SecondBackup    *lateBackup
	ctx             context.Context
	ReadOnly        bool       // no write permission anywhere: edit buttons are hidden
	SN              i18n.Names // status names by role in the workflow of the page
	NoQueue         bool       // the workflow of the page has no queue: a sprint takes an issue as it is
	Custom          []customColumn
	GroupsCollapsed bool
	GroupFields     groupings // the own fields of the switch, on the screens that have it
	Create          createForm
}

func (c common) language() string { return c.Lang }

func (c common) issueTypes() issue.Types { return c.Types }

func (c common) people() service.People { return c.People }

func (c common) reqCtx() context.Context {
	if c.ctx == nil {
		return context.Background()
	}
	return c.ctx
}

func (c common) names() i18n.Names {
	if c.SN == nil {
		return i18n.FallbackNames(c.Lang)
	}
	return c.SN
}

func (c *common) forWorkflow(w *workflow.Workflow) {
	c.SN, c.NoQueue = workflow.NamesOfWorkflow(w, c.Lang), w != nil && w.NoQueue()
}

type lateBackup struct {
	At       string // empty when there is no copy at all
	OtherKey bool
}

// nil: nothing to say
func (b *backupWatch) banner() *lateBackup {
	last, late := b.state()
	if !late {
		return nil
	}
	b.mu.Lock()
	l := &lateBackup{OtherKey: b.otherKey}
	b.mu.Unlock()
	if !last.IsZero() {
		l.At = last.UTC().Format(store.TimeLayout)
	}
	return l
}

type sprintPick struct {
	T     *store.Task
	Quick *service.SprintDTO
	Chip  bool
}

func (a *app) common(r *http.Request, nav, title string) common {
	show := truthy(r.URL.Query().Get("archived_projects"))
	projects, _ := a.svc.Projects().List(r.Context(), show)
	labels, _ := a.svc.Labels().List(r.Context())
	quick, _ := a.svc.Sprints().Quick(r.Context())
	var versions []*service.VersionDTO
	if p := r.URL.Query().Get("project"); p != "" {
		versions, _ = a.svc.Versions().List(r.Context(), p, true)
	}
	sprints, _ := a.svc.Sprints().List(r.Context(), false)
	me := ""
	ownerName := store.Owner()
	if p := service.PrincipalOf(r.Context()); p != nil {
		me = p.Name
		if !p.Owner {
			ownerName = p.Name // Entries made in the interface carry this name, see userAuthor.
		}
	}
	noPw := false
	var backup, second *lateBackup
	if service.IsAdmin(r.Context()) && service.PrincipalOf(r.Context()) != nil {
		noPw = a.svc.Users().OwnerWithoutPassword(r.Context())
		backup, second = a.backup.banner(), a.second.banner()
	}
	unread, _ := a.svc.Notifications().Unread(r.Context(), "")
	people, _ := a.svc.Users().People(r.Context())
	types, typeSets := a.typesOfPage(r.Context(), projects)
	collapsed := false
	if nav == "sprints" || nav == "backlog" || nav == "search" {
		collapsed = a.svc.Projects().GroupsCollapsed(r.Context(), r.URL.Query().Get("project"), projects)
	}
	c := common{Create: a.createForm(r.Context(), projects, sprints), UsageOn: a.svc.Usage().Enabled(), GroupsCollapsed: collapsed, Nav: nav, TitleKey: title, OwnerNoPw: noPw, Backup: backup, SecondBackup: second, Query: r.URL.Query(), Projects: projects, Labels: labels, Versions: versions, Sprints: sprints,
		People: people, Me: me, IsAdmin: service.IsAdmin(r.Context()), ReadOnly: a.readOnly(r.Context()), ctx: r.Context(),
		PointScale: store.PointScale, LinkTypes: store.LinkTypes, Types: types, TypeSets: typeSets, SetsJSON: setsJSON(typeSets),
		TopTypes: strings.Join(types.OfLevel(issue.LevelTop), " "), SubTypes: strings.Join(types.OfLevel(issue.LevelSub), " "), Owner: ownerName, ShowArchived: show,
		Unread: unread, Quick: quick, Lang: langOf(r), URI: r.URL.RequestURI()}
	if nav == "search" || nav == "backlog" || nav == "sprints" {
		c.Custom = inChosen(a.customColumns(r.Context(), people), projects, r.URL.Query().Get("project"))
	}
	// The issue page takes the names of the issue's own workflow.
	if nav != "task" {
		c.forWorkflow(a.svc.Workflows().PageModel(r.Context(), r.URL.Query().Get("project")))
	}
	return c
}

type pageNames interface {
	reqCtx() context.Context
	names() i18n.Names
	language() string
	issueTypes() issue.Types
	people() service.People
}

// Tokens expand inside tr/trk/trh before escaping, so the ready HTML is left alone.
func (a *app) render(w http.ResponseWriter, r *http.Request, t *template.Template, data pageNames) {
	a.renderCode(w, r, http.StatusOK, t, data)
}

func (a *app) renderCode(w http.ResponseWriter, r *http.Request, code int, t *template.Template, data pageNames) {
	body, err := a.execute(t, data)
	if err != nil {
		log.Printf("шаблон: %v", err)
		barePage(w, r, http.StatusInternalServerError, i18n.Tr(data.language(), "err.internal"))
		return
	}
	writeHTML(w, code, body)
}

func (a *app) execute(t *template.Template, data pageNames) ([]byte, error) {
	c, err := t.Clone()
	if err != nil {
		return nil, err
	}
	c = c.Funcs(langFuncs(data.language(), data.names())).Funcs(peopleFuncs(data.language(), data.people())).Funcs(storeFuncsCtx(data.reqCtx(), a.store, data.language())).Funcs(typeFuncs(data.language(), data.issueTypes())).Funcs(a.rightFuncs(data.reqCtx()))
	var buf bytes.Buffer
	if err := c.ExecuteTemplate(&buf, "layout", data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func uiErr(w http.ResponseWriter, r *http.Request, err error) {
	code := i18n.ErrCode(err)
	logFailure(r, code, err)
	msg := i18n.ErrText(langOf(r), err)
	for u := w; u != nil; {
		if bw, ok := u.(*browserWriter); ok {
			bw.fail(r, code, msg)
			return
		}
		next, ok := u.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		u = next.Unwrap()
	}
	barePage(w, r, code, msg)
}

type card struct {
	*store.Task
	Targets []workflow.WStatus
	Run     *service.RunDTO
	Via     string // the queue passed on the way to the backlog
	// only the board of a simple project counts them
	Comments, Files int
}

// Space separated, for drag and drop.
func (c card) Allowed() string {
	keys := make([]string, len(c.Targets))
	for i, s := range c.Targets {
		keys[i] = s.Key
	}
	return strings.Join(keys, " ")
}

// A card dropped on a category column takes the first allowed status.
func (c card) CatTargets() string {
	seen := map[string]bool{}
	var parts []string
	for _, s := range c.Targets {
		if !seen[s.Category] {
			seen[s.Category] = true
			parts = append(parts, s.Category+"="+s.Key)
		}
	}
	return strings.Join(parts, " ")
}

type column struct {
	Key      string // status key (project board) or category (shared board)
	Label    string
	Color    string
	ByStatus bool
	Cards    []card
	Points   int
	WIP      *int
	Category string
	Chosen   bool // shown by the saved column setting
	// The status holds sprint issues although its category is backlog, see workflow.SprintQueue.
	SprintQueue bool
	// Without a sprint on the board, the column holds only what waits in an open sprint.
	sprintOnly bool
	// Per project on the board of all projects, nil where the status has none.
	limits map[string]*int
	Over   []overLimit
	Add    bool // the workflow lets a new issue into the column
	Total  int  // all cards of project and sprint whatever the filter, counted only with a limit
}

func (c *column) WIPText() string {
	if c.WIP == nil {
		return strconv.Itoa(len(c.Cards))
	}
	return strconv.Itoa(len(c.Cards)) + " / " + strconv.Itoa(*c.WIP)
}

type overLimit struct {
	Project      string
	Cards, Limit int
}

// On the board of all projects the limits add up. One project without a limit leaves no number.
func (c *column) limit(projects []*service.ProjectDTO) {
	sum, all := 0, true
	for _, p := range projects {
		if n, ok := c.limits[p.Key]; ok {
			if all = all && n != nil; n != nil {
				sum += *n
			}
		}
	}
	if all && sum > 0 {
		c.WIP = &sum
	}
}

func (c *column) limited() bool {
	for _, n := range c.limits {
		if n != nil {
			return true
		}
	}
	return c.WIP != nil
}

// InSprint: a card added to the column joins the sprint of the board.
func (c *column) InSprint() bool { return c.Category != "backlog" || c.SprintQueue }

func (c *column) Limit() int { return *c.WIP }

// Filters hid some cards of a column with a limit.
func (c *column) Filtered() bool { return c.WIP != nil && c.Total != len(c.Cards) }

func (a *app) cards(r *http.Request, tasks []*store.Task) []card {
	wfs := map[int64]*workflow.Workflow{}
	runs, err := a.svc.Runs().Marks(r.Context())
	if err != nil {
		logFailure(r, http.StatusInternalServerError, err)
	}
	out := make([]card, len(tasks))
	for i, t := range tasks {
		out[i] = card{Task: t}
		if t.Category != "done" && t.Category != "cancelled" {
			out[i].Run = runs[t.ID]
		}
		if t.ProjectArchived {
			continue // read only
		}
		w := wfs[t.WorkflowID]
		if w == nil {
			w, _ = a.svc.Workflows().Model(r.Context(), t.WorkflowID)
			wfs[t.WorkflowID] = w
		}
		if w != nil {
			out[i].Targets = issue.AllowedFrom(w, t)
			out[i].Via = viaLabel(w, t)
		}
	}
	return out
}

func (a *app) pageBoard(w http.ResponseWriter, r *http.Request) { a.board(w, r, nil) }

// open is a card of a simple project shown over the board.
func (a *app) board(w http.ResponseWriter, r *http.Request, open *store.TaskDetail) {
	q := r.URL.Query()
	simple := a.simpleProject(r.Context(), q.Get("project"))
	if simple {
		// The filter form of the full board comes along, and this screen can neither show nor clear it.
		kept := url.Values{}
		for _, k := range []string{"project", "q", "archived", "archived_projects"} {
			if q.Has(k) {
				kept[k] = q[k]
			}
		}
		q = kept
	}
	f, err := filterFromQuery(q)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if f.Sort == "" {
		f.Sort = "priority"
	}
	// No parameter means the running sprint, an empty sprint= means the whole board.
	var sprint *service.SprintDTO
	sprintNote := ""
	if simple {
		// The order is made by hand and sprints are ignored.
		f.Sort, f.Sprint = "rank", ""
	}
	if !q.Has("sprint") && !simple {
		if sp, _ := a.svc.Sprints().Active(r.Context()); sp != nil {
			f.Sprint = "active"
		}
	}
	if f.Sprint != "" && !strings.EqualFold(f.Sprint, "none") {
		if strings.EqualFold(f.Sprint, "active") {
			sprint, _ = a.svc.Sprints().Active(r.Context())
		} else if id, err := strconv.ParseInt(f.Sprint, 10, 64); err == nil {
			sprint, _ = a.svc.Sprints().Get(r.Context(), id)
		}
		if sprint == nil {
			sprintNote = i18n.Tr(langOf(r), "brd.note.no_sprint")
			if strings.EqualFold(f.Sprint, "active") {
				sprintNote = i18n.Tr(langOf(r), "brd.note.no_active")
			}
			f.Sprint = ""
		}
	}
	// Cancelled only with "archived". A sprint board also shows issues not started.
	cats := []string{"active", "waiting", "done"}
	if f.Sprint != "" && !strings.EqualFold(f.Sprint, "none") {
		cats = append([]string{"backlog"}, cats...)
	}
	if simple && cats[0] != "backlog" {
		cats = append([]string{"backlog"}, cats...)
	}
	if f.IncludeArchived || simple {
		cats = append(cats, "cancelled")
	}
	f.Category, f.Status = cats, nil
	var saved []issue.BoardColumn
	if f.Project != "" && !simple {
		if saved, err = a.svc.Projects().BoardColumns(r.Context(), f.Project); err != nil {
			uiErr(w, r, err)
			return
		}
	}
	backlogToo := cats[0] == "backlog"
	sprintBoard := f.Sprint != "" && !strings.EqualFold(f.Sprint, "none")
	// On the board of all sprints a queue holds what waits in an open sprint and the panel holds the rest.
	// A column chosen for the board holds everything.
	allSprints := !simple && f.Sprint == ""
	type wfStatus struct {
		wf  int64
		key string
	}
	queues := map[wfStatus]bool{}
	if len(saved) > 0 {
		f.Category = nil // any status may be a column, and hidden ones are counted
	} else if allSprints {
		f.Category, f.Queued = append([]string{"backlog"}, cats...), true
	}
	var bar quickBar
	if !simple {
		bar = a.quickBar(r, f.Project)
		f.Also = bar.queries()
	}
	tasks, problem, err := a.listTasks(r, &f)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var cols []*column
	var wf *workflow.Workflow
	var layout []service.ColumnSlot
	byKey := map[string]*column{}
	if f.Project != "" {
		if wf, err = a.svc.Workflows().ProjectModel(r.Context(), f.Project); err != nil {
			uiErr(w, r, err)
			return
		}
		layout = service.BoardLayout(wf, saved)
		for _, slot := range layout {
			st := slot.Status
			queues[wfStatus{wf.ID, st.Key}] = slot.Queue
			if !slot.Drawn(backlogToo || allSprints && slot.Queue, f.IncludeArchived || simple) {
				continue
			}
			c := &column{Key: st.Key, Label: st.Label, Color: st.Color, ByStatus: true, WIP: st.WIP, Category: st.Category,
				Chosen: slot.Listed && slot.Shown, SprintQueue: slot.Queue}
			cols = append(cols, c)
			byKey[st.Key] = c
		}
	} else {
		// Workflows share status keys: one column per key, in the order of the first workflow.
		wfs, err := a.svc.Workflows().Models(r.Context())
		if err != nil {
			uiErr(w, r, err)
			return
		}
		for _, w := range wfs {
			prev := -1
			for _, st := range w.Statuses {
				// A workflow no project uses brings no sprint queue to the shared board.
				queue := len(w.Projects) > 0 && w.SprintQueue(&st)
				queues[wfStatus{w.ID, st.Key}] = queue
				if (st.Category == "backlog" && !backlogToo && !(allSprints && queue)) || (st.Category == "cancelled" && !f.IncludeArchived) {
					continue
				}
				if c := byKey[st.Key]; c != nil {
					c.SprintQueue = c.SprintQueue || queue
					// The key is another kind of status here, so its issues show whatever the sprint.
					if allSprints && c.Category == "backlog" && st.Category != "backlog" {
						c.Category = st.Category
					}
					limitBy(c, w, st.WIP)
					for i, x := range cols {
						if x == c {
							prev = i
						}
					}
					continue
				}
				c := &column{Key: st.Key, Label: st.Label, Color: st.Color, ByStatus: true, limits: map[string]*int{}, Category: st.Category,
					SprintQueue: queue}
				limitBy(c, w, st.WIP)
				byKey[st.Key] = c
				cols = append(cols[:prev+1], append([]*column{c}, cols[prev+1:]...)...)
				prev++
			}
		}
	}
	for _, c := range cols {
		c.sprintOnly = allSprints && c.Category == "backlog" && !c.Chosen
	}
	waits := func(t *store.Task) bool {
		return queues[wfStatus{t.WorkflowID, t.Status}] && t.SprintID != nil && t.SprintState != "closed"
	}
	if f.Queued {
		tasks = slices.DeleteFunc(tasks, func(t *store.Task) bool { return t.Category == "backlog" && !waits(t) })
	}
	for _, cd := range a.cards(r, tasks) {
		c := byKey[cd.Status]
		if c == nil || c.sprintOnly && !waits(cd.Task) {
			continue
		}
		c.Cards = append(c.Cards, cd)
		if cd.Points != nil {
			c.Points += *cd.Points
		}
	}
	// Status follows sprint, so a sprint holds no backlog issues. A sprint queue stays on its board.
	kept := cols[:0]
	for _, c := range cols {
		if c.Category == "backlog" && len(c.Cards) == 0 && !simple && !c.Chosen && !(sprintBoard && c.SprintQueue) {
			continue
		}
		kept = append(kept, c)
	}
	cols = kept
	a.markAddable(r.Context(), cols, f.Project, sprint)
	for _, c := range cols {
		// A new issue has no sprint here, so it would go to the panel.
		c.Add = c.Add && !c.sprintOnly
	}
	size := boardSize(boardPref(r, "size"))
	c := a.common(r, "board", "title.board")
	for _, col := range cols {
		if f.Project == "" {
			col.limit(c.Projects)
		}
	}
	if err := countColumns(r.Context(), a.svc.Tasks().List, cols, f, c.Projects); err != nil {
		uiErr(w, r, err)
		return
	}
	gs := systemGroupings
	if !simple {
		gs = a.offered(r.Context(), a.groupings(r.Context()), c.Projects, f.Project)
	}
	by := gs.get(boardPref(r, "lanes"), true)
	c.GroupFields = gs.Listed()
	showPanel := !simple && !service.BacklogInColumns(layout, sprintBoard) &&
		a.svc.Projects().BoardBacklogShown(r.Context(), f.Project, c.Projects)
	shown, hidden, hiddenURL := len(tasks), 0, ""
	if len(saved) > 0 {
		shown = 0
		for _, col := range cols {
			shown += len(col.Cards)
		}
		onBoard := map[int64]bool{}
		for _, col := range cols {
			for _, cd := range col.Cards {
				onBoard[cd.ID] = true
			}
		}
		away := hiddenOnBoard(tasks, layout, backlogToo, f.IncludeArchived, showPanel && !sprintBoard, onBoard)
		if hidden = len(away); hidden > 0 {
			hiddenURL = hiddenSearchURL(f, away)
		}
	}
	if (q.Get("q") != "" || q.Get("jql") != "") && problem == nil && len(tasks) == 0 {
		a.countEmptySearch(r)
	}
	var panel backlogPanel
	if showPanel {
		panel = a.boardBacklog(r, f, q.Get("bq"))
	}
	projName := "" // empty means all projects, the template names it
	for _, p := range c.Projects {
		if f.Project != "" && p.Key == f.Project {
			projName = p.Name
		}
	}
	if f.Sprint != q.Get("sprint") { // The filter shows the choice the board was opened with.
		c.Query.Set("sprint", f.Sprint)
	}
	if sprint != nil {
		c.Title = c.Tr("title.board_sprint", sprint.Name)
	}
	c.Scripts = []string{"/static/board.js", "/static/groups.js", "/static/move.js"}
	if f.Project != "" && service.PrincipalOf(r.Context()).Require(service.PermAdminister, f.Project) == nil {
		bar.Configure = "/settings/projects/" + url.PathEscape(f.Project) + "#quick"
	} else if f.Project == "" && service.IsAdmin(r.Context()) {
		bar.Configure = "/settings/workspace#quick"
	}
	code := http.StatusOK
	if problem != nil {
		code = http.StatusBadRequest
	}
	var view *simpleView
	if simple {
		view = a.simpleBoard(r, &c, f, projName, cols)
	}
	if view != nil && open != nil {
		view.Card, view.Empty = a.cardWindow(r, &c, open), false
		c.Title = open.Handle() + " " + open.Title
		c.Scripts = append(c.Scripts, "/static/simplecard.js", "/static/launch.js")
	}
	a.renderCode(w, r, code, a.pg(r).board, boardPage{c, cols, a.boardLanes(r.Context(), cols, by), by.mode(), size, panel, wf,
		showPanel, f.IncludeArchived, sprint, sprintNote, projName, problem, bar, shown, hidden, hiddenURL, view})
}

func (a *app) simpleProject(ctx context.Context, key string) bool {
	if key == "" {
		return false
	}
	p, err := a.svc.Projects().Get(ctx, key)
	return err == nil && p.Mode == "simple"
}

// Reports whether anything beyond project and sprint is filtered.
func narrowed(f store.Filter) bool {
	f.Project, f.Sprint, f.Category, f.Status, f.Sort = "", "", nil, nil, ""
	f.IncludeArchived, f.ArchivedProject, f.Queued = false, false, false
	return !reflect.DeepEqual(f, store.Filter{})
}

func limitBy(c *column, w *workflow.Workflow, wip *int) {
	for _, p := range w.Projects {
		c.limits[p] = wip
	}
}

// The WIP limit and its color count all cards of the column, each project against its own limit.
func countColumns(ctx context.Context, list func(context.Context, store.Filter) ([]*store.Task, error), cols []*column, f store.Filter,
	projects []*service.ProjectDTO) error {
	var keys, waiting []string // waiting: the columns that hold only what waits in a sprint, when f does not say so itself
	n := map[string]map[string]int{}
	for _, c := range cols {
		c.Total = len(c.Cards)
		n[c.Key] = map[string]int{}
		for _, cd := range c.Cards {
			n[c.Key][cd.Project]++
		}
		switch {
		case !c.limited():
		case c.sprintOnly && !f.Queued:
			waiting = append(waiting, c.Key)
		default:
			keys = append(keys, c.Key)
		}
	}
	if len(keys)+len(waiting) > 0 && narrowed(f) {
		for _, q := range []struct {
			keys   []string
			queued bool
		}{{keys, f.Queued}, {waiting, true}} {
			if len(q.keys) == 0 {
				continue
			}
			all := map[string]map[string]int{}
			if _, err := list(ctx, store.Filter{Project: f.Project, Sprint: f.Sprint, Category: f.Category, Queued: q.queued, Status: q.keys,
				IncludeArchived: f.IncludeArchived, ArchivedProject: f.ArchivedProject, CountByProject: all}); err != nil {
				return err
			}
			for key, by := range all {
				for p, k := range by {
					n[key][p] = max(n[key][p], k) // JQL may also show long closed issues.
				}
			}
		}
	}
	for _, c := range cols {
		if !c.limited() {
			continue
		}
		c.Total = 0
		for _, k := range n[c.Key] {
			c.Total += k
		}
		if f.Project != "" {
			if c.WIP != nil && c.Total > *c.WIP {
				c.Over = []overLimit{{Cards: c.Total, Limit: *c.WIP}}
			}
			continue
		}
		for _, p := range projects {
			if l := c.limits[p.Key]; l != nil && n[c.Key][p.Key] > *l {
				c.Over = append(c.Over, overLimit{p.Name, n[c.Key][p.Key], *l})
			}
		}
	}
	return nil
}

// On a JQL error the list comes without it, with an explanation.
func (a *app) listTasks(r *http.Request, f *store.Filter) ([]*store.Task, *jqlProblem, error) {
	tasks, err := a.svc.Tasks().List(r.Context(), *f)
	if err == nil || f.JQL == "" || i18n.ErrCode(err) != http.StatusBadRequest {
		return tasks, nil, err
	}
	problem := a.jqlProblem(r, "jql", f.JQL)
	if problem == nil {
		return nil, nil, err
	}
	f.JQL = ""
	tasks, err = a.svc.Tasks().List(r.Context(), *f)
	return tasks, problem, err
}

type kv struct {
	Key   string
	Label string
	Color string
	Val   int
}

type bulkOption struct{ Value, Label string }

// Statuses of the workflow for a project, categories for all.
func (a *app) bulkOptions(ctx context.Context, project, lang string) []bulkOption {
	var bulk []bulkOption
	if project != "" {
		if wf, err := a.svc.Workflows().ForProject(ctx, project); err == nil {
			for _, st := range wf.Statuses {
				bulk = append(bulk, bulkOption{"status:" + st.Key, st.Label})
			}
			return bulk
		}
	}
	for _, c := range workflow.Categories {
		bulk = append(bulk, bulkOption{"category:" + c.Key, i18n.Tr(lang, "cat."+c.Key) + " " + i18n.Tr(lang, "bulk.by_category")})
	}
	return bulk
}

func (a *app) pageBacklog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := filterFromQuery(q)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	f.Backlog = true
	if f.Sort == "" {
		f.Sort = "rank"
	}
	tasks, problem, err := a.listTasks(r, &f)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	// The page's own filters do not apply.
	all, err := a.svc.Tasks().List(r.Context(), store.Filter{Backlog: true, Project: f.Project, ArchivedProject: f.ArchivedProject})
	if err != nil {
		uiErr(w, r, err)
		return
	}
	// Marked issues are not part of the list summary.
	all = slices.DeleteFunc(all, func(t *store.Task) bool { return t.NextSprint })
	sum := store.Summarize(all, f.ArchivedProject)
	var byStatus, byProject []kv
	for _, st := range sum.ByStatus {
		byStatus = append(byStatus, kv{st.Key, st.Label, st.Color, st.Points})
	}
	for p, v := range sum.PointsByProject {
		byProject = append(byProject, kv{Key: p, Label: p, Val: v})
	}
	sort.Slice(byProject, func(i, j int) bool { return byProject[i].Val > byProject[j].Val })
	var next nextGroup
	if problem == nil {
		if tasks, next, err = a.splitNext(r.Context(), f, tasks); err != nil {
			uiErr(w, r, err)
			return
		}
	}
	pts := 0
	for _, t := range tasks {
		if t.Points != nil {
			pts += *t.Points
		}
	}
	bulk := a.bulkOptions(r.Context(), f.Project, langOf(r))
	c := a.common(r, "backlog", "title.backlog")
	c.Scripts = []string{"/static/groups.js", "/static/move.js"}
	for i := range byProject {
		for _, p := range c.Projects {
			if p.Key == byProject[i].Key {
				byProject[i].Label = p.Name
			}
		}
	}
	filtered := false
	for k, v := range q {
		filtered = filtered || (k != "group" && strings.Join(v, "") != "" && !(k == "sort" && v[0] == "rank"))
	}
	if (q.Get("q") != "" || q.Get("jql") != "") && problem == nil && len(tasks)+len(next.Tasks) == 0 {
		a.countEmptySearch(r)
	}
	gs := a.offered(r.Context(), a.groupings(r.Context()), c.Projects, r.URL.Query().Get("project"))
	by := gs.choice(r, "backlog")
	mode := by.mode()
	c.GroupFields = gs.Listed()
	code := http.StatusOK
	if problem != nil {
		code = http.StatusBadRequest
	}
	a.renderCode(w, r, code, a.pg(r).backlog, struct {
		common
		Tasks     []*store.Task
		Summary   *store.Summary
		ByStatus  []kv
		ByProject []kv
		Ranked    bool // can be dragged and moved by arrows
		Points    int
		Bulk      []bulkOption
		Group     string
		Groups    []*listGroup
		Problem   *jqlProblem
		Next      nextGroup
		Filtered  bool // a filter in the address opens the panel
		ByValue   bool
	}{c, tasks, sum, byStatus, byProject, f.Sort == "rank", pts, bulk, mode, a.groupTasks(r.Context(), tasks, by), problem, next,
		filtered, f.Sort == "score"})
}

// Old /t/{id|KEY} addresses redirect to /browse/KEY.
func (a *app) pageLegacyTask(w http.ResponseWriter, r *http.Request) {
	a.browseRedirect(w, r, r.PathValue("key"))
}

func (a *app) browseRedirect(w http.ResponseWriter, r *http.Request, ref string) {
	id, err := a.svc.Resolve(r.Context(), ref)
	if err == nil {
		var d *store.Task
		if d, err = a.svc.Tasks().Get(r.Context(), id); err == nil {
			to := d.URL()
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
			w.Header().Set("Cache-Control", "no-cache") // Browsers cache a 301 forever, and a key may move away and come back.
			http.Redirect(w, r, to, http.StatusMovedPermanently)
			return
		}
	}
	uiErr(w, r, err)
}

// Case is ignored. A number or a former key redirects to the current one.
func (a *app) pageBrowse(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("key")
	id, err := a.svc.Resolve(r.Context(), raw)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	d, err := a.svc.Tasks().Detail(r.Context(), id)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if d.Key == "" && raw != strconv.FormatInt(id, 10) || d.Key != "" && !strings.EqualFold(raw, d.Key) {
		a.browseRedirect(w, r, raw)
		return
	}
	a.renderTask(w, r, d)
}

func (a *app) renderTask(w http.ResponseWriter, r *http.Request, d *store.TaskDetail) {
	if a.simpleProject(r.Context(), d.Project) {
		r2 := r.Clone(r.Context())
		q := r2.URL.Query()
		q.Set("project", d.Project)
		if d.ProjectArchived {
			q.Set("archived_projects", "1")
		}
		r2.URL.RawQuery = q.Encode()
		a.board(w, r2, d)
		return
	}
	c := a.common(r, "task", "")
	if wf, err := a.svc.Workflows().Model(r.Context(), d.WorkflowID); err == nil {
		c.forWorkflow(wf)
		if d.SprintID != nil {
			_, lerr := issue.SprintMoveStatus(wf, d.Task.Placed(), nil)
			d.Task.NoLeave = lerr != nil && !workflow.IsClosed(d.Category)
		}
	}
	c.Title = d.Handle() + " " + d.Title
	c.Scripts = []string{"/static/issue.js", "/static/launch.js"}
	// The issue's own project is listed even if archived.
	open, _ := a.svc.Projects().List(r.Context(), false)
	c.Projects = open
	if d.Project != "" {
		found := false
		for _, p := range open {
			found = found || p.Key == d.Project
		}
		if !found {
			if p, err := a.svc.Projects().Get(r.Context(), d.Project); err == nil {
				c.Projects = append(c.Projects, p)
			}
		}
	}

	a.render(w, r, a.pg(r).task, a.issueData(r.Context(), c, d))
}

func (a *app) attachMax() int64 {
	max, _ := a.svc.Attachments().Limits()
	return max
}

type relRow struct {
	Version *service.VersionDTO
	Tasks   []*store.Task
	Targets []*service.VersionDTO // the nearest first
}

func (a *app) pageReleases(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := a.common(r, "releases", "title.releases")
	var proj *service.ProjectDTO
	want := r.URL.Query().Get("project")
	for _, p := range c.Projects {
		if p.Key == want || (want == "" && proj == nil) {
			proj = p
		}
	}
	if proj == nil && want != "" {
		if p, err := a.svc.Projects().Get(ctx, want); err == nil {
			proj = p
		}
	}
	var rows []relRow
	if proj != nil {
		c.Title = c.Tr("title.releases") + " · " + proj.Name
		vs, err := a.svc.Versions().List(ctx, proj.Key, true)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		for _, v := range vs {
			row := relRow{Version: v}
			if row.Tasks, err = a.svc.Versions().Tasks(ctx, v.ID); err != nil {
				uiErr(w, r, err)
				return
			}
			// The page is still needed without the list of targets.
			row.Targets, _ = a.svc.Versions().ReleaseTargets(ctx, v.ID)
			rows = append(rows, row)
		}
	}
	a.render(w, r, a.pg(r).releases, struct {
		common
		Project *service.ProjectDTO
		Rows    []relRow
	}{c, proj, rows})
}

type sprintBlock struct {
	Sprint *service.SprintDTO
	Tasks  []*store.Task
	All    int // all in the sprint ignoring the project filter, for the delete confirmation
	Open   int
	Chart  template.HTML
	Groups []*listGroup
}

// Capacity and commitment stay those of the whole sprint.
func sprintOfProject(sp *service.SprintDTO, tasks []*store.Task, project string) *service.SprintDTO {
	c := *sp
	c.Tasks, c.Done, c.Points, c.DonePoints, c.Unestimated = 0, 0, 0, 0, 0
	for _, t := range tasks {
		if t.Project != project || t.Category == "cancelled" {
			continue
		}
		c.Tasks++
		pts := 0
		if t.Points != nil {
			pts = *t.Points
		} else {
			c.Unestimated++
		}
		c.Points += pts
		if t.Category == "done" {
			c.Done++
			c.DonePoints += pts
		}
	}
	return &c
}

// empty: no neighbour
func neighbour(sp *service.SprintDTO, q url.Values) template.URL {
	if sp == nil {
		return ""
	}
	to := "/sprints/" + strconv.FormatInt(sp.ID, 10)
	if len(q) > 0 {
		to += "?" + q.Encode()
	}
	return template.URL(to)
}

func closedResetURL(q url.Values) string {
	n := url.Values{}
	for _, k := range []string{"project", "group", "archived_projects"} {
		if v := q.Get(k); v != "" {
			n.Set(k, v)
		}
	}
	n.Set("closed", "1")
	return "/sprints?" + n.Encode() + "#closed"
}

func (a *app) pageSprints(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := a.common(r, "sprints", "title.sprints")
	c.Scripts = []string{"/static/groups.js", "/static/move.js"}
	var proj *service.ProjectDTO
	if want := r.URL.Query().Get("project"); want != "" {
		proj, _ = a.svc.Projects().Get(ctx, want)
	}
	data := struct {
		common
		Project       *service.ProjectDTO
		Active        *sprintBlock
		Planned       []*sprintBlock
		Closed        []*service.ClosedSprintDTO
		ClosedQ       string
		ClosedReset   string
		ClosedN       int
		ClosedOpen    bool // closed=1 or a search is on
		Backlog       []*store.Task
		BacklogGroups []*listGroup
		Next          nextGroup
		Targets       []*service.SprintDTO
		Group         string
		Via           map[int64]string // the queue a row passes on its way to the backlog
		Bulk          []bulkOption
	}{Via: map[int64]string{}, common: c, Project: proj, ClosedQ: strings.TrimSpace(r.URL.Query().Get("cq"))}
	gs := a.offered(ctx, a.groupings(ctx), c.Projects, r.URL.Query().Get("project"))
	by := gs.choice(r, "sprints")
	data.Group, data.GroupFields = by.mode(), gs.Listed()
	data.ClosedReset = closedResetURL(r.URL.Query())
	data.ClosedOpen = r.URL.Query().Get("closed") != "" || data.ClosedQ != ""
	{
		all, err := a.svc.Sprints().List(ctx, true)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		for _, sp := range all {
			if sp.State == "closed" {
				data.ClosedN++
				continue
			}
			b := &sprintBlock{Sprint: sp}
			if b.Tasks, err = a.svc.Sprints().Tasks(ctx, sp.ID); err != nil {
				uiErr(w, r, err)
				return
			}
			rows, err := a.planRows(ctx, langOf(r), b.Tasks)
			if err != nil {
				uiErr(w, r, err)
				return
			}
			for _, row := range rows {
				data.Via[row.T.ID] = row.Via
			}
			// Completing and deleting act on the whole sprint.
			b.All = len(b.Tasks)
			for _, t := range b.Tasks {
				if !workflow.IsClosed(t.Category) {
					b.Open++
				}
			}
			if proj != nil {
				b.Sprint = sprintOfProject(sp, b.Tasks, proj.Key)
				kept := b.Tasks[:0]
				for _, t := range b.Tasks {
					if t.Project == proj.Key {
						kept = append(kept, t)
					}
				}
				b.Tasks = kept
			} else {
				sort.SliceStable(b.Tasks, func(i, j int) bool { return b.Tasks[i].Project < b.Tasks[j].Project })
			}
			data.Targets = append(data.Targets, sp)
			b.Groups = a.groupTasks(ctx, b.Tasks, by)
			if sp.State == "active" {
				days, err := a.svc.Sprints().Burndown(ctx, sp.ID)
				if err != nil {
					uiErr(w, r, err)
					return
				}
				b.Chart = view.BurndownSVGLang(langOf(r), days)
				data.Active = b
			} else {
				data.Planned = append(data.Planned, b)
			}
		}
		bf := store.Filter{Sprint: "none",
			Category: []string{"backlog", "active", "waiting"}, Sort: "rank"}
		if proj != nil {
			bf.Project, bf.ArchivedProject = proj.Key, true
		}
		data.Backlog, err = a.svc.Tasks().List(ctx, bf)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		if data.Backlog, data.Next, err = a.splitNext(ctx, bf, data.Backlog); err != nil {
			uiErr(w, r, err)
			return
		}
		data.BacklogGroups = a.groupTasks(ctx, data.Backlog, by)
		if data.Closed, err = a.svc.Sprints().ClosedList(ctx, data.ClosedQ); err != nil {
			uiErr(w, r, err)
			return
		}
	}
	bulkProject := ""
	if proj != nil {
		bulkProject = proj.Key
	}
	data.Bulk = a.bulkOptions(ctx, bulkProject, langOf(r))
	a.render(w, r, a.pg(r).sprints, data)
}

// Running and planned sprints live on /sprints.
func (a *app) pageSprintHistory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		uiErr(w, r, i18n.NotFound("err.nf.sprint", r.PathValue("id")))
		return
	}
	pick := q.Get("sprint")
	q.Del("sprint")
	if to, err := strconv.ParseInt(pick, 10, 64); err == nil && to != id {
		to := "/sprints/" + strconv.FormatInt(to, 10)
		if len(q) > 0 {
			to += "?" + q.Encode()
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	sp, err := a.svc.Sprints().Get(ctx, id)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if sp.State != "closed" {
		http.Redirect(w, r, "/sprints", http.StatusSeeOther)
		return
	}
	f := service.HistFilter{Q: strings.TrimSpace(q.Get("iq")), Project: q.Get("project"), Assignee: q.Get("assignee"), Type: q.Get("type")}
	h, err := a.svc.Sprints().History(ctx, id, f)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	assignees, err := a.svc.Tasks().Assignees(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	projects, err := a.svc.Projects().List(ctx, true)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	days, err := a.svc.Sprints().Burndown(ctx, id)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var chart template.HTML
	if len(days) > 0 {
		chart = view.BurndownSVGLang(langOf(r), days)
	}
	c := a.common(r, "sprints", "title.sprints")
	c.Scripts = []string{"/static/sprint_closed.js"}
	c.Title = c.Tr("title.sprint_closed", h.Sprint.Name)
	a.render(w, r, a.pg(r).sprintHist, struct {
		common
		H           *service.SprintHistoryDTO
		F           service.HistFilter
		Assignees   []string
		Chart       template.HTML
		PrevHref    template.URL
		NextHref    template.URL
		AllProjects []*service.ProjectDTO
	}{c, h, f, assignees, chart, neighbour(h.Prev, q), neighbour(h.Next, q), projects})
}

// The last project opened in settings.
const settingsProjectCookie = "tb_settings_project"

// The last project, else the first that is not archived.
func (a *app) pageSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	projects, err := a.settingsProjects(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if wf := r.URL.Query().Get("wf"); wf != "" {
		http.Redirect(w, r, "/settings/workspace?wf="+url.QueryEscape(wf), http.StatusFound)
		return
	}
	pick := ""
	if want := r.URL.Query().Get("cl"); want != "" {
		for _, p := range projects {
			if p.Key == want {
				pick = want
			}
		}
	}
	if pick != "" {
		http.Redirect(w, r, "/settings/projects/"+url.PathEscape(pick), http.StatusFound)
		return
	}
	if ck, err := r.Cookie(settingsProjectCookie); err == nil {
		for _, p := range projects {
			if p.Key == ck.Value {
				pick = p.Key
			}
		}
	}
	for _, p := range projects {
		if pick == "" && !p.Archived {
			pick = p.Key
		}
	}
	if pick == "" && len(projects) > 0 {
		pick = projects[0].Key
	}
	if pick == "" {
		http.Redirect(w, r, "/settings/workspace", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/settings/projects/"+url.PathEscape(pick), http.StatusFound)
}

type gitSettings struct {
	Project  string
	ReadOnly bool
	Admin    bool // may set the common token
	Repos    []service.GitRepoDTO
	Server   *service.GitProjectServerDTO // nil without a connector
}

func (a *app) pageSettingsProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := service.PrincipalOf(ctx).Require(service.PermAdminister, r.PathValue("key")); err != nil {
		uiErr(w, r, err)
		return
	}
	projects, err := a.settingsProjects(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var proj *service.ProjectDTO
	for _, p := range projects {
		if p.Key == r.PathValue("key") {
			proj = p
		}
	}
	if proj == nil {
		uiErr(w, r, i18n.NotFound("err.nf.project", r.PathValue("key")))
		return
	}
	wfs, err := a.svc.Workflows().Shared(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var cur *service.WorkflowView
	for i := range wfs {
		if wfs[i].ID == proj.WorkflowID {
			cur = &wfs[i]
		}
	}
	shared, err := a.svc.Workflows().Shared(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	// The own columns of a simple project are not in the list of workflows.
	if cur == nil {
		if v, err := a.svc.Workflows().Get(ctx, proj.WorkflowID); err == nil {
			cur = v
		}
	}
	board, err := a.svc.Projects().BoardSettings(ctx, proj.Key)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var slots []service.ColumnSlot
	if proj.Mode != "simple" {
		model, err := a.svc.Workflows().ProjectModel(ctx, proj.Key)
		saved, err2 := a.svc.Projects().BoardColumns(ctx, proj.Key)
		if err = errors.Join(err, err2); err != nil {
			uiErr(w, r, err)
			return
		}
		slots = service.BoardLayout(model, saved)
	}
	people, err := a.svc.Permissions().ProjectPeople(ctx, proj.Key)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	labels, _ := a.svc.Labels().List(ctx)
	quick, err := a.svc.QuickFilters().List(ctx, proj.Key)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: settingsProjectCookie, Value: proj.Key, Path: "/settings", MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode, HttpOnly: true})
	c := a.common(r, "settings", "title.settings")
	c.Scripts = []string{"/static/settings.js", "/static/people.js", "/static/extensions.js"}
	git, err := a.svc.Git().List(ctx, proj.Key)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	gitView := gitSettings{Project: proj.Key, ReadOnly: proj.Archived, Admin: service.CanManageTokens(ctx), Repos: git.Repos}
	if len(git.Servers) > 0 {
		gitView.Server = &git.Servers[0]
	}
	var launch *service.LaunchSettingsDTO
	if service.IsAdmin(ctx) {
		if launch, err = a.svc.Runs().Settings(ctx, proj.Key); err != nil {
			uiErr(w, r, err)
			return
		}
		c.Scripts = append(c.Scripts, "/static/launch.js")
	}
	var ext *projectExtensions
	list, err := a.svc.Extensions().ForProject(ctx, proj.Key)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	// A simple project keeps its rules, which are listed and cannot be changed there.
	asleep := proj.Mode == "simple"
	if len(list) > 0 && (!asleep || slices.ContainsFunc(list, func(e service.ProjectExtensionDTO) bool { return e.On })) {
		ext = &projectExtensions{Asleep: asleep, Project: proj.Key, ReadOnly: proj.Archived, AllOff: a.svc.Extensions().AllOff(), MaxFails: extension.MaxFails, List: list}
	}
	var fields *projectFields
	var typeRows []projectTypeRow
	if proj.Mode != "simple" {
		if typeRows, err = a.projectTypeRows(ctx, proj.Key); err != nil {
			uiErr(w, r, err)
			return
		}
		if fields, err = a.projectFields(ctx, proj.Key); err != nil {
			uiErr(w, r, err)
			return
		}
	}
	a.render(w, r, a.pg(r).settings, struct {
		common
		AllProjects    []*service.ProjectDTO
		Project        *service.ProjectDTO
		Workflows      []service.WorkflowView
		Current        *service.WorkflowView
		ShowBacklog    bool
		CollapseGroups bool
		Columns        []service.ColumnSlot
		LabelCount     int
		People         *service.ProjectPeopleDTO
		Launch         *service.LaunchSettingsDTO
		Git            gitSettings
		Quick          []service.QuickDTO
		Perms          []string
		Extensions     *projectExtensions
		Fields         *projectFields
		TypeRows       []projectTypeRow
	}{c, projects, proj, shared, cur, board.ShowBacklog, board.CollapseGroups, slots, len(labels), people, launch, gitView, quick, service.Permissions(), ext, fields, typeRows})
}

func (a *app) pageImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := a.svc.Import().Allowed(ctx); err != nil {
		uiErr(w, r, err)
		return
	}
	projects, err := a.svc.Projects().List(ctx, false)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	wfs, err := a.svc.Workflows().Shared(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	c := a.common(r, "settings", "title.settings")
	c.Scripts = []string{"/static/import.js"}
	a.render(w, r, a.pg(r).imports, struct {
		common
		Projects  []*service.ProjectDTO
		Workflows []service.WorkflowView
	}{c, projects, wfs})
}

func (a *app) pageSettingsWorkspace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := service.RequireAdmin(ctx); err != nil {
		uiErr(w, r, err)
		return
	}
	wfs, err := a.svc.Workflows().Shared(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	audit, _ := a.svc.Audit().Recent(ctx, 40)
	var cur *service.WorkflowView
	if v, err := strconv.ParseInt(r.URL.Query().Get("wf"), 10, 64); err == nil {
		for i := range wfs {
			if wfs[i].ID == v {
				cur = &wfs[i]
			}
		}
	}
	if cur == nil && len(wfs) > 0 {
		cur = &wfs[0]
	}
	c := a.common(r, "settings", "title.settings")
	c.Scripts = []string{"/static/settings.js", "/static/extensions.js"}
	demo, err := a.svc.Demo().State(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	quick, err := a.svc.QuickFilters().List(ctx, "")
	if err != nil {
		uiErr(w, r, err)
		return
	}
	servers, err := a.svc.Git().Servers(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	installed, err := a.svc.Extensions().List(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	ext := extensionList{List: installed, AllOff: a.svc.Extensions().AllOff(), CanInstall: service.CanManageTokens(ctx), MaxFails: extension.MaxFails}
	// Another process may have turned it on or off.
	if err := a.svc.Usage().Load(ctx); err != nil {
		log.Printf("usage statistics: %v", err)
	}
	recording := a.svc.Usage().Enabled()
	fields, projects, err := a.fieldLines(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	types, err := a.typeSection(ctx, projects)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	a.render(w, r, a.pg(r).settingsWS, struct {
		common
		Workflows     []service.WorkflowView
		Current       *service.WorkflowView
		Audit         []service.AuditEntryDTO
		Demo          service.DemoDTO
		Quick         []service.QuickDTO
		Git           []service.GitServerDTO
		Ext           extensionList
		Recording     bool
		Fields        []fieldLine
		FieldProjects []*service.ProjectDTO
		TypeList      *typeSection
	}{c, wfs, cur, audit, demo, quick, servers, ext, recording, fields, projects, types})
}
