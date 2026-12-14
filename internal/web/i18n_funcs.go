package web

import (
	"fmt"
	"html/template"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Функции шаблонов, зависящие от языка. Имена прежних функций сохранены (typeEn,
// durEn, whenEn…): они переопределяют одноимённые из funcs.
func langFuncs(lang string, names i18n.Names) template.FuncMap {
	tl := func(key string, args ...any) string { return i18n.TrWith(lang, key, names, args...) }
	tn := func(key string, n any, args ...any) string { return i18n.TrnWith(lang, key, names, n, args...) }
	dur := func(mins int) string {
		h, m := mins/60, mins%60
		switch {
		case h == 0:
			return tl("dur.m", m)
		case m == 0:
			return tl("dur.h", h)
		}
		return tl("dur.hm", h, m)
	}
	hoursOf := func(h *float64) string {
		if h == nil {
			return ""
		}
		return dur(store.HoursToMin(*h))
	}
	typeL := func(t string) string { return store.TypeNameLang(lang, t) }
	catL := func(c string) string {
		if workflow.ValidCategory(c) {
			return tl("cat." + c)
		}
		return c
	}
	date := func(d string) string {
		t, err := time.Parse(store.DateLayout, d)
		if err != nil {
			return d
		}
		return formatDate(lang, t)
	}
	when := func(stamp string) string {
		t, err := time.Parse(store.TimeLayout, stamp)
		if err != nil {
			return stamp
		}
		return whenLang(lang, t.In(time.Local))
	}
	size := func(n int64) string {
		switch {
		case n >= 1<<20:
			return tl("size.mb", fmt.Sprintf("%.1f", float64(n)/(1<<20)))
		case n >= 1<<10:
			if n < 10<<10 {
				return tl("size.kb", fmt.Sprintf("%.1f", float64(n)/(1<<10)))
			}
			return tl("size.kb", fmt.Sprintf("%.0f", float64(n)/(1<<10)))
		}
		return tl("size.b", n)
	}
	ago := func(stamp string) string {
		t, err := time.Parse(store.TimeLayout, stamp)
		if err != nil {
			return stamp
		}
		d := time.Since(t)
		switch {
		case d < time.Minute:
			return tl("ago.now")
		case d < time.Hour:
			return tl("ago.min", int(d.Minutes()))
		case d < 24*time.Hour:
			if int(d.Hours()) == 1 {
				return tl("ago.hour")
			}
			return tl("ago.hours", int(d.Hours()))
		case d < 48*time.Hour:
			return tl("ago.yesterday")
		case d < 7*24*time.Hour:
			return tn("ago.days", int(d.Hours()/24))
		}
		return tl("ago.on", whenLang(lang, t.In(time.Local)))
	}
	return template.FuncMap{
		"tr":  tl,
		"trn": tn,
		// tickLabel — подпись деления роадмапа: «02.01» по понедельникам, иначе «Dec 2026» / «дек 2026».
		"tickLabel": func(tk service.RoadmapTickDTO) string {
			if tk.Week {
				return tk.At.Format("02.01")
			}
			l := tl(fmt.Sprintf("month.%d", int(tk.At.Month())))
			if tk.ShowYear {
				l += " " + tk.At.Format("2006")
			}
			return l
		},
		"relbar": func(rp service.ReleaseProgressDTO) template.HTML { return view.RelBarSVGLang(lang, rp, names) },
		// ageOf — «<1 h», «3 h», «2 d» по часам в статусе.
		"ageOf": func(h int) string {
			switch {
			case h < 1:
				return tl("age.lt1")
			case h < 48:
				return tl("age.h", h)
			}
			return tl("age.d", h/24)
		},
		// trh — то же, что tr, но каталожная строка содержит разметку (<code>): каталог доверенный.
		"trh": func(key string) template.HTML { return template.HTML(names.ExpandHTML(i18n.RawTr(lang, key))) },
		// trk — сообщение по ключу prefix+name; нет такого — fallback (если дан), иначе само name.
		"trk": func(prefix, name string, fallback ...string) string {
			if v, ok := i18n.Catalogs[lang][prefix+name]; ok {
				return names.Expand(v)
			}
			if v, ok := i18n.Catalogs[i18n.DefaultLng][prefix+name]; ok {
				return names.Expand(v)
			}
			if len(fallback) > 0 && fallback[0] != "" {
				return fallback[0]
			}
			return name
		},
		// grpName — имя группы отчёта статуса: «без проекта»/«без эпика» по языку, остальное как есть.
		"grpName": func(handle, name string) string {
			if handle != "" {
				return name
			}
			switch name {
			case service.NoProjectName:
				return tl("st.no_project")
			case service.NoEpicName:
				return tl("st.no_epic")
			}
			return name
		},
		"ava":       func(name string, large bool) template.HTML { return avatar(lang, name, large) },
		"typeEn":    typeL,
		"typeLabel": typeL,
		"catEn":     catL,
		"catLabel":  catL,
		"statusHint": func(cat string) string {
			if workflow.ValidCategory(cat) {
				return tl("hint." + cat)
			}
			return ""
		},
		"priorityEn": func(p int) string {
			return view.PriorityName(lang, p)
		},
		"durEn":   dur,
		"dur":     func(h float64) string { return dur(store.HoursToMin(h)) },
		"mins":    dur,
		"hoursEn": hoursOf,
		"sizeEn":  size,
		"fsize":   size,
		"whenEn":  when,
		"when":    when,
		"dateEn":  date,
		"date":    date,
		"agoEn":   ago,
		"ago": func(stamp string) string { // столбец Updated: «4 min ago», «yesterday», «Dec 2»
			t, err := time.Parse(store.TimeLayout, stamp)
			if err != nil {
				return stamp
			}
			d := time.Since(t)
			switch {
			case d < time.Minute:
				return tl("ago.now")
			case d < time.Hour:
				return tl("ago.min", int(d/time.Minute))
			case d < 24*time.Hour:
				return tl("ago.h", int(d/time.Hour))
			case d < 48*time.Hour:
				return tl("ago.yesterday")
			case t.Year() == time.Now().Year():
				return shortLang(lang, t.In(time.Local))
			}
			return formatDate(lang, t.In(time.Local))
		},
		"shortDate": func(d string) string {
			t, err := time.Parse(store.DateLayout, d)
			if err != nil {
				return d
			}
			if lang == i18n.LangRU {
				return t.Format("02.01")
			}
			return t.Format("Jan 2")
		},
	}
}

// whenLang — «Dec 4, 08:51» (с годом, если не текущий) / «04.12.2026 08:51».
func whenLang(lang string, t time.Time) string {
	if lang == i18n.LangRU {
		return t.Format("02.01.2006 15:04")
	}
	if t.Year() != time.Now().Year() {
		return t.Format("Jan 2, 2006 15:04")
	}
	return t.Format("Jan 2, 15:04")
}

func shortLang(lang string, t time.Time) string {
	if lang == i18n.LangRU {
		return t.Format("02.01")
	}
	return t.Format("Jan 2")
}
