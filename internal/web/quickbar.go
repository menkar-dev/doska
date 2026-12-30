package web

import (
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

type quickButton struct {
	ID, Name, Desc, JQL string // JQL — как показывать (ключи статусов)
	On                  bool

	query string // как выполнять
}

type quickBar struct {
	Items     []quickButton
	Mode      string // open | shut | auto — без выбора решает ширина экрана
	On        int
	Value     string // включённые, для адреса
	Configure string
	Broken    []string
}

var builtinQuick = []struct{ id, name, desc, jql string }{
	{"mine", "qf.mine", "qf.mine_desc", "assignee = currentUser()"},
	{"created", "qf.created", "qf.created_desc", "creator = currentUser()"},
	{"recent", "qf.recent", "qf.recent_desc", "updated >= -1d"},
}

// Неизвестный, удалённый или чужой номер в адресе просто не включается.
func (a *app) quickBar(r *http.Request, project string) quickBar {
	bar := quickBar{Mode: "auto"}
	if c, err := r.Cookie("tb_qf"); err == nil && (c.Value == "open" || c.Value == "shut") {
		bar.Mode = c.Value
	}
	lang := langOf(r)
	asked := map[string]bool{}
	for _, v := range r.URL.Query()["qf"] {
		for _, id := range strings.Split(v, ",") {
			asked[strings.TrimSpace(id)] = true
		}
	}
	for _, b := range builtinQuick {
		bar.Items = append(bar.Items, quickButton{ID: b.id, Name: i18n.Tr(lang, b.name), Desc: i18n.Tr(lang, b.desc), JQL: b.jql, query: b.jql})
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
