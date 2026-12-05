package main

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

var snToken = regexp.MustCompile(`\{sn:([a-z]+)\}`)

// snMap — имена статусов по ролям одного процесса.
type snMap map[string]string

// namesOfWorkflow — имена по ролям процесса w: у каждой роли первый статус в порядке процесса.
func namesOfWorkflow(w *Workflow, lang string) snMap {
	n := snMap{}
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
	for _, r := range snRoles {
		if got[r.Role] != "" {
			n[r.Role] = got[r.Role]
		} else {
			n[r.Role] = rawTr(lang, r.Fallback)
		}
	}
	return n
}

func (n snMap) sub(s string, f func(string) string) string {
	if n == nil || !strings.Contains(s, "{sn:") {
		return s
	}
	return snToken.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := n[m[4:len(m)-1]]; ok {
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
func fallbackNames(lang string) snMap { return namesOfWorkflow(nil, lang) }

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
