package web

import (
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

type quickButton struct {
	ID, Name, Desc, JQL string // JQL — как показывать (ключи статусов)
	On                  bool
	Pinned              bool // stays beside "Filters"

	query string // как выполнять
}

type quickBar struct {
	Items     []quickButton
	On        int
	Value     string // включённые, для адреса
	Configure string
	Broken    []string
}

var builtinQuick = []struct{ id, name, desc, jql string }{
	{"mine", "qf.mine", "qf.mine_desc", "assignee = currentUser()"},
	{"waiting", "dash.waiting_me", "qf.waiting_desc", ""},
	{"created", "qf.created", "qf.created_desc", "creator = currentUser()"},
	{"recent", "qf.recent", "qf.recent_desc", "updated >= -1d"},
}

// Неизвестный, удалённый или чужой номер в адресе просто не включается.
func (a *app) quickBar(r *http.Request, project string) quickBar {
	bar := quickBar{}
	lang := langOf(r)
	asked := map[string]bool{}
	for _, v := range r.URL.Query()["qf"] {
		for _, id := range strings.Split(v, ",") {
			asked[strings.TrimSpace(id)] = true
		}
	}
	for _, b := range builtinQuick {
		pinned := b.id == "mine" || b.id == "waiting"
		if b.id == "waiting" {
			b.jql, b.desc = a.waitingFilter(r, project)
		}
		bar.Items = append(bar.Items, quickButton{ID: b.id, Name: i18n.Tr(lang, b.name), Desc: i18n.Tr(lang, b.desc), JQL: b.jql, query: b.jql, Pinned: pinned})
	}
	own, err := a.svc.QuickFilters().Board(r.Context(), project)
	if err != nil {
		logFailure(r, i18n.ErrCode(err), err)
	}
	for _, f := range own {
		bar.Items = append(bar.Items, quickButton{ID: strconv.FormatInt(f.ID, 10), Name: f.Name, Desc: f.Description, JQL: f.JQL, query: f.Query()})
	}
	var on []string
	for i := range bar.Items {
		b := &bar.Items[i]
		if !asked[b.ID] {
			continue
		}
		// сломанный фильтр не должен ронять доску
		if se, err := a.svc.Suggest().Explain(r.Context(), b.JQL); err != nil {
			log.Printf("быстрый фильтр %s: %v", b.ID, err)
		} else if se != nil {
			se.Localize(lang)
			bar.Broken = append(bar.Broken, i18n.Tr(lang, "qf.broken", b.Name, se.Message))
			continue
		}
		b.On = true
		on = append(on, b.ID)
	}
	bar.On, bar.Value = len(on), strings.Join(on, ",")
	return bar
}

// The owner waits for the statuses flagged so, as on the dashboard; everybody else for their own issues in waiting.
func (a *app) waitingFilter(r *http.Request, project string) (jql, desc string) {
	const own, ownDesc = "category = waiting AND assignee = currentUser()", "qf.waiting_own_desc"
	if p := service.PrincipalOf(r.Context()); p != nil && !p.Owner {
		return own, ownDesc
	}
	keys, err := a.waitsOwnerKeys(r, project)
	if err != nil {
		logFailure(r, i18n.ErrCode(err), err)
	}
	if len(keys) == 0 {
		return own, ownDesc
	}
	return `status in ("` + strings.Join(keys, `", "`) + `") AND category = waiting`, "qf.waiting_desc"
}

func (a *app) waitsOwnerKeys(r *http.Request, project string) ([]string, error) {
	var keys []string
	if project != "" {
		wf, err := a.svc.Workflows().ProjectModel(r.Context(), project)
		if err != nil {
			return nil, err
		}
		for _, st := range wf.Statuses {
			if st.WaitsOwner {
				keys = append(keys, st.Key)
			}
		}
		return keys, nil
	}
	wfs, err := a.svc.Workflows().List(r.Context())
	if err != nil {
		return nil, err
	}
	for _, w := range wfs {
		for _, st := range w.Statuses {
			if st.WaitsOwner && !slices.Contains(keys, st.Key) {
				keys = append(keys, st.Key)
			}
		}
	}
	return keys, nil
}

func (b quickBar) part(pinned bool) []quickButton {
	var out []quickButton
	for _, f := range b.Items {
		if f.Pinned == pinned {
			out = append(out, f)
		}
	}
	return out
}

func (b quickBar) Pinned() []quickButton { return b.part(true) }
func (b quickBar) Rest() []quickButton   { return b.part(false) }

func (b quickBar) queries() []string {
	var out []string
	for _, f := range b.Items {
		if f.On {
			out = append(out, f.query)
		}
	}
	return out
}

// Что сохранит ★: запрос доски вместе с включёнными быстрыми фильтрами.
func (b quickBar) SaveJQL(q url.Values) string {
	parts := []string{}
	if base := filterJQL(q); base != "" {
		parts = append(parts, base)
	}
	for _, f := range b.Items {
		if f.On {
			parts = append(parts, "("+f.JQL+")")
		}
	}
	return strings.Join(parts, " AND ")
}
