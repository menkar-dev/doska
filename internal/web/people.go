package web

import (
	"html/template"
	"regexp"
	"strings"
	"sync"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

func init() {
	for k, v := range peopleFuncs(i18n.LangEN, nil) {
		funcs[k] = v
	}
}

func peopleFuncs(lang string, p service.People) template.FuncMap {
	return template.FuncMap{
		"who":      p.Name,
		"whoTitle": p.Title,
		"whoAttr": func(sig string) template.HTMLAttr {
			if p.Name(sig) == sig {
				return ""
			}
			// The space matters: templates write <span{{whoAttr .}}>, else the element becomes "spantitle".
			return template.HTMLAttr(` title="` + template.HTMLEscapeString(p.Title(sig)) + `"`)
		},
		"isAgent":   p.IsAgent,
		"ava":       func(sig string, large bool) template.HTML { return avatar(lang, p, sig, large) },
		"eventText": func(text string) string { return namedEvent(p, text) },
	}
}

var assigneeEvent = sync.OnceValue(func() *regexp.Regexp {
	var labels []string
	for _, l := range i18n.Langs {
		labels = append(labels, regexp.QuoteMeta(i18n.Tr(l, "fld.h.Assignee")))
	}
	return regexp.MustCompile(`^((?:` + strings.Join(labels, "|") + `): )(.+?) → (.+?)( \([^()]*\))?$`)
})

// Feed and inbox events are text, so only assignee changes and whole signatures are rewritten.
func namedEvent(p service.People, text string) string {
	m := assigneeEvent().FindStringSubmatch(text)
	if m == nil {
		return text
	}
	return m[1] + p.Name(m[2]) + " → " + p.Name(m[3]) + m[4]
}
