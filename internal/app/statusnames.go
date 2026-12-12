package app

import (
	"context"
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
func hasNameToken(s string) bool { return strings.Contains(s, "{sn:") || strings.Contains(s, "{place:") }

// placeNames — ключи place.* языка (с откатом на английский) как "place:имя[:форма]".
func placeNames(lang string, into snMap) {
	for _, l := range []string{defaultLng, lang} {
		for k, v := range catalogs[l] {
			if rest, ok := strings.CutPrefix(k, "place."); ok {
				into["place:"+strings.ReplaceAll(rest, ".", ":")] = v
			}
		}
	}
}

// snMap — имена статусов по ролям одного процесса.
type snMap map[string]string

// namesOfWorkflow — имена по ролям процесса w: у каждой роли первый статус в порядке процесса.
func namesOfWorkflow(w *Workflow, lang string) snMap {
	var roles StatusRoles
	if w != nil {
		roles = w.Roles()
	}
	byRole := func(role string) string {
		if st := w.Status(roles.First(role)); st != nil {
			return st.Label
		}
		return ""
	}
	byCat := func(cat string) string {
		if w != nil {
			if st := w.FirstOf(cat); st != nil {
				return st.Label
			}
		}
		return ""
	}
	got := map[string]string{"backlog": byCat("backlog"), "done": byCat("done"), "cancelled": byCat("cancelled")}
	if w != nil {
		got["queue"], got["active"], got["review"] = byRole(roleQueue), byRole(roleProgress), byRole(roleReview)
		got["owner"], got["device"] = byRole(roleWaitsOwner), byRole(roleWaitsDevice)
	}
	return namesFromRoles(lang, got)
}

// namesFromRoles — имена по ролям из got; роль без имени берёт запасную подпись каталога.
func namesFromRoles(lang string, got map[string]string) snMap {
	n := snMap{}
	placeNames(lang, n)
	for _, r := range snRoles {
		if got[r.Role] != "" {
			n[r.Role] = got[r.Role]
		} else {
			n[r.Role] = rawTr(lang, r.Fallback)
		}
	}
	return n
}

func (n snMap) lookup(sm []string) (string, bool) {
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

func (n snMap) sub(s string, f func(string) string) string {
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
func (n snMap) Expand(s string) string { return n.sub(s, func(v string) string { return v }) }

// expandFmt — для строки, которую дальше разберёт Sprintf или i18n.js: «%» в имени удваивается.
func (n snMap) expandFmt(s string) string {
	return n.sub(s, func(v string) string { return strings.ReplaceAll(v, "%", "%%") })
}

// expandHTML — для каталожной разметки (trh): имя экранируется.
func (n snMap) expandHTML(s string) string { return n.sub(s, template.HTMLEscapeString) }

// fallbackNames — имена без процесса: подписи категорий из каталога.
func fallbackNames(lang string) snMap { return namesFromRoles(lang, nil) }

// namesOfProject — имена процесса проекта ("" или неизвестный — процесс по умолчанию).
func (s *Store) namesOfProject(ctx context.Context, project, lang string) snMap {
	w, err := s.WorkflowOf(ctx, project)
	if err != nil && project != "" {
		w, err = s.WorkflowOf(ctx, "")
	}
	if err != nil {
		return fallbackNames(lang)
	}
	return namesOfWorkflow(w, lang)
}
