package main

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

var funcs = template.FuncMap{
	"statusLabel": func(s string) string { return statusLabels[s] },
	"md":          renderMarkdown,
	"hashes":      hashList,
	"join":        strings.Join,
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
		t, err := time.Parse(timeLayout, stamp)
		if err != nil {
			return stamp
		}
		return t.In(time.Local).Format("02.01.2006 15:04")
	},
	"date": func(d string) string {
		t, err := time.Parse(dateLayout, d)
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
	"isAgent": func(a string) bool { return a != "" && a != owner },
	"eqi":     func(a *int, b int) bool { return a != nil && *a == b },
	"seq": func(n int) []int {
		s := make([]int, n)
		for i := range s {
			s[i] = i + 1
		}
		return s
	},
	"list": func(v ...any) []any { return v },
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
}

type pages struct{ board, backlog, task *template.Template }

func loadPages() (*pages, error) {
	base, err := template.New("").Funcs(funcs).ParseFS(webFS, "web/layout.html")
	if err != nil {
		return nil, err
	}
	one := func(name string) (*template.Template, error) {
		c, err := base.Clone()
		if err != nil {
			return nil, err
		}
		return c.ParseFS(webFS, "web/"+name)
	}
	var p pages
	if p.board, err = one("board.html"); err != nil {
		return nil, err
	}
	if p.backlog, err = one("backlog.html"); err != nil {
		return nil, err
	}
	if p.task, err = one("task.html"); err != nil {
		return nil, err
	}
	return &p, nil
}

func (a *app) routesUI(mux *http.ServeMux) {
	static, _ := fs.Sub(webFS, "web/static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", a.pageBoard)
	mux.HandleFunc("GET /backlog", a.pageBacklog)
	mux.HandleFunc("GET /t/{id}", a.pageTask)
}

// common — то, что нужно каждой странице: навигация и словари для фильтров.
type common struct {
	Nav        string
	Title      string
	Query      url.Values
	Projects   []string
	Tags       []string
	Statuses   []string
	PointScale []int
	LinkTypes  any
	Owner      string
	Backup     *BackupStatus
}

func (a *app) common(r *http.Request, nav, title string) common {
	projects, _ := a.store.Projects(r.Context())
	tags, _ := a.store.Tags(r.Context())
	return common{Nav: nav, Title: title, Query: r.URL.Query(), Projects: projects, Tags: tags,
		Statuses: statuses, PointScale: pointScale, LinkTypes: LinkTypes, Owner: owner,
		Backup: a.backups.Status()}
}

func (a *app) render(w http.ResponseWriter, t *template.Template, data any) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		log.Printf("шаблон: %v", err)
		http.Error(w, "ошибка шаблона", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}

func uiErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, ErrInvalid):
		code = http.StatusBadRequest
	default:
		log.Printf("ошибка: %v", err)
	}
	http.Error(w, err.Error(), code)
}

type column struct {
	Status string
	Label  string
	Tasks  []*Task
	Points int
}

func (a *app) pageBoard(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := filterFromQuery(q)
	if err != nil {
		uiErr(w, err)
		return
	}
	if f.Sort == "" {
		f.Sort = "priority"
	}
	f.Status = boardStatuses
	if f.IncludeArchived {
		f.Status = append(append([]string{}, boardStatuses...), "cancelled")
	}
	tasks, err := a.store.List(r.Context(), f)
	if err != nil {
		uiErr(w, err)
		return
	}
	var cols []*column
	byStatus := map[string]*column{}
	for _, st := range f.Status {
		c := &column{Status: st, Label: statusLabels[st]}
		cols = append(cols, c)
		byStatus[st] = c
	}
	for _, t := range tasks {
		c := byStatus[t.Status]
		c.Tasks = append(c.Tasks, t)
		if t.Points != nil {
			c.Points += *t.Points
		}
	}
	backlog, _ := a.store.List(r.Context(), Filter{Backlog: true})
	a.render(w, a.pages.board, struct {
		common
		Columns      []*column
		BacklogCount int
		Archived     bool
	}{a.common(r, "board", "Доска"), cols, len(backlog), f.IncludeArchived})
}

type kv struct {
	Key   string
	Label string
	Val   int
}

func (a *app) pageBacklog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := filterFromQuery(q)
	if err != nil {
		uiErr(w, err)
		return
	}
	f.Backlog = true
	if f.Sort == "" {
		f.Sort = "rank"
	}
	tasks, err := a.store.List(r.Context(), f)
	if err != nil {
		uiErr(w, err)
		return
	}
	sum, err := a.store.Summary(r.Context())
	if err != nil {
		uiErr(w, err)
		return
	}
	var byStatus, byProject []kv
	for _, st := range statuses {
		if v, ok := sum.PointsByStatus[st]; ok {
			byStatus = append(byStatus, kv{st, statusLabels[st], v})
		}
	}
	for p, v := range sum.PointsByProject {
		byProject = append(byProject, kv{p, p, v})
	}
	sort.Slice(byProject, func(i, j int) bool { return byProject[i].Val > byProject[j].Val })
	pts := 0
	for _, t := range tasks {
		if t.Points != nil {
			pts += *t.Points
		}
	}
	a.render(w, a.pages.backlog, struct {
		common
		Tasks     []*Task
		Summary   *Summary
		ByStatus  []kv
		ByProject []kv
		Ranked    bool // ручной порядок: можно таскать и двигать стрелками
		Points    int
	}{a.common(r, "backlog", "Бэклог"), tasks, sum, byStatus, byProject, f.Sort == "rank", pts})
}

func (a *app) pageTask(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		uiErr(w, err)
		return
	}
	d, err := a.store.Detail(r.Context(), id)
	if err != nil {
		uiErr(w, err)
		return
	}
	// В интерфейсе журнал — свежим сверху, рядом с полем комментария; API отдаёт по порядку.
	for i, j := 0, len(d.Log)-1; i < j; i, j = i+1, j-1 {
		d.Log[i], d.Log[j] = d.Log[j], d.Log[i]
	}
	assignees, _ := a.store.Assignees(r.Context())
	a.render(w, a.pages.task, struct {
		common
		T         *TaskDetail
		Assignees []string
	}{a.common(r, "task", "#"+strconv.FormatInt(id, 10)+" "+d.Title), d, assignees})
}
