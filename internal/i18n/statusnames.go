package i18n

import (
	"html/template"
	"regexp"
	"strings"
)

// Имя статуса в строке каталога — токен {sn:роль}. Его раскрывает функция перевода (trWith,
// tr/trk/trh шаблонов страницы) до подстановки аргументов и экранирования; пользовательский текст
// через раскрытие не проходит. Роль без статуса в процессе — запасная подпись cat.*/role.*.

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

// Токен {place:имя} или {place:имя:форма} — название места («общий бэклог»), а не статуса: значение
// лежит в ключах place.имя[.форма] каталога языка страницы, переименование — правка этих ключей.
// Форма — падеж или регистр (gen, acc, prep, mid); нет формы — берётся mid, затем основное имя.
func hasNameToken(s string) bool {
	return strings.Contains(s, "{sn:") || strings.Contains(s, "{place:")
}

// placeNames — ключи place.* языка (с откатом на английский) как "place:имя[:форма]".
func placeNames(lang string, into Names) {
	for _, l := range []string{DefaultLng, lang} {
		for k, v := range Catalogs[l] {
			if rest, ok := strings.CutPrefix(k, "place."); ok {
				into["place:"+strings.ReplaceAll(rest, ".", ":")] = v
			}
		}
	}
}

// Names — имена статусов по ролям одного процесса.
type Names map[string]string

// NamesFromRoles — имена по ролям из got; роль без имени берёт запасную подпись каталога.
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

// Expand — имена вместо токенов, как есть.
func (n Names) Expand(s string) string { return n.sub(s, func(v string) string { return v }) }

// ExpandFmt — для строки, которую дальше разберёт Sprintf или i18n.js: «%» в имени удваивается.
func (n Names) ExpandFmt(s string) string {
	return n.sub(s, func(v string) string { return strings.ReplaceAll(v, "%", "%%") })
}

// ExpandHTML — для каталожной разметки (trh): имя экранируется.
func (n Names) ExpandHTML(s string) string { return n.sub(s, template.HTMLEscapeString) }

// FallbackNames — имена без процесса: подписи категорий из каталога.
func FallbackNames(lang string) Names { return NamesFromRoles(lang, nil) }
