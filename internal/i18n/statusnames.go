package i18n

import (
	"html/template"
	"regexp"
	"strings"
)

// {sn:role} is expanded before arguments and escaping, so user text never passes through. A role without a
// status takes the cat.*/role.* label. {place:name[:form]} names a place: keys place.name[.form], then mid.

var snRoles = []struct{ Role, Fallback string }{
	{"backlog", "cat.backlog"},
	{"queue", "role.queue"},
	{"active", "cat.active"},
	{"review", "role.review"},
	{"owner", "role.waits_owner"},
	{"device", "role.waits_device"},
	{"done", "cat.done"},
	{"cancelled", "cat.cancelled"},
}

var snToken = regexp.MustCompile(`\{(sn|place):([a-z]+(?::[a-z]+)?)\}`)

func hasNameToken(s string) bool {
	return strings.Contains(s, "{sn:") || strings.Contains(s, "{place:")
}

// falls back to English
func placeNames(lang string, into Names) {
	for _, l := range []string{DefaultLng, lang} {
		for k, v := range Catalogs[l] {
			if rest, ok := strings.CutPrefix(k, "place."); ok {
				into["place:"+strings.ReplaceAll(rest, ".", ":")] = v
			}
		}
	}
}

type Names map[string]string

func NamesFromRoles(lang string, got map[string]string) Names {
	n := Names{}
	placeNames(lang, n)
	for _, r := range snRoles {
		if got[r.Role] != "" {
			n[r.Role] = got[r.Role]
		} else {
			n[r.Role] = RawTr(lang, r.Fallback)
		}
	}
	return n
}

func (n Names) lookup(sm []string) (string, bool) {
	if sm[1] == "sn" {
		v, ok := n[sm[2]]
		return v, ok
	}
	name, _, _ := strings.Cut(sm[2], ":")
	for _, k := range []string{"place:" + sm[2], "place:" + name + ":mid", "place:" + name} {
		if v, ok := n[k]; ok {
			return v, true
		}
	}
	return "", false
}

func (n Names) sub(s string, f func(string) string) string {
	if n == nil || !hasNameToken(s) {
		return s
	}
	return snToken.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := n.lookup(snToken.FindStringSubmatch(m)); ok {
			return f(v)
		}
		return m
	})
}

func (n Names) Expand(s string) string { return n.sub(s, func(v string) string { return v }) }

// "%" in a name is doubled: Sprintf or i18n.js parses the string next
func (n Names) ExpandFmt(s string) string {
	return n.sub(s, func(v string) string { return strings.ReplaceAll(v, "%", "%%") })
}

// the name is escaped
func (n Names) ExpandHTML(s string) string { return n.sub(s, template.HTMLEscapeString) }

func FallbackNames(lang string) Names { return NamesFromRoles(lang, nil) }
