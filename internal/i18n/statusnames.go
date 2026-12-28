package i18n

import (
	"html/template"
	"regexp"
	"strings"
)

// Токен {sn:роль} раскрывается до аргументов и экранирования, пользовательский текст через раскрытие не проходит. Роль без статуса — запасная подпись cat.*/role.*.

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

// {place:имя[:форма]} — название места, а не статуса: ключи place.имя[.форма]; нет формы — mid, затем основное имя.
func hasNameToken(s string) bool {
	return strings.Contains(s, "{sn:") || strings.Contains(s, "{place:")
}

// с откатом на английский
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

// «%» в имени удваивается: строку дальше разберёт Sprintf или i18n.js
func (n Names) ExpandFmt(s string) string {
	return n.sub(s, func(v string) string { return strings.ReplaceAll(v, "%", "%%") })
}

// имя экранируется
func (n Names) ExpandHTML(s string) string { return n.sub(s, template.HTMLEscapeString) }

func FallbackNames(lang string) Names { return NamesFromRoles(lang, nil) }
