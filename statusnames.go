package main

import (
	"context"
	"html/template"
	"regexp"
	"strings"
)

// Имена статусов в интерфейсе берутся из процесса, а не из каталога сообщений.
// В строке каталога имя статуса пишется токеном {sn:роль}; роли — snRoles.
// Раскрывает токены тот, кто знает процесс страницы: render (HTML), jsMessages
// (строки для скриптов). Go-функция tr раскрывает их запасными именами из
// каталога (cat.*, role.*), поэтому токен не просачивается в JSON API.

// snRoles — роль → ключ запасной подписи в каталоге, если в процессе такой роли нет.
var snRoles = []struct{ Role, Fallback string }{
	{"backlog", "cat.backlog"},
	{"queue", "role.queue"},
	{"active", "cat.active"},
	{"review", "role.review"},
	{"waiting", "cat.waiting"},
	{"owner", "role.waits_owner"},
	{"device", "role.waits_device"},
	{"done", "cat.done"},
	{"cancelled", "cat.cancelled"},
}

var snToken = regexp.MustCompile(`\{sn:([a-z]+)\}`)

// snMap — имена статусов по ролям одного процесса.
type snMap map[string]string

// namesOfWorkflow — имена по ролям процесса w (nil — только запасные имена).
func namesOfWorkflow(w *Workflow, lang string) snMap {
	n := snMap{}
	var roles StatusRoles
	if w != nil {
		roles = w.Roles()
	}
	label := func(key string) string {
		if key == "" {
			return ""
		}
		if st := w.Status(key); st != nil {
			return st.Label
		}
		return ""
	}
	first := func(cat string) string {
		if w == nil {
			return ""
		}
		if st := w.FirstOf(cat); st != nil {
			return st.Label
		}
		return ""
	}
	// «Ждёт» — вся категория, а не один статус: имя берём, только если статус единственный.
	waiting := ""
	if w != nil {
		var ws []WStatus
		for _, st := range w.Statuses {
			if st.Category == "waiting" {
				ws = append(ws, st)
			}
		}
		if len(ws) == 1 {
			waiting = ws[0].Label
		}
	}
	got := map[string]string{
		"backlog":   first("backlog"),
		"queue":     label(roles.First(roleQueue)),
		"active":    label(roles.First(roleProgress)),
		"review":    label(roles.First(roleReview)),
		"waiting":   waiting,
		"owner":     label(roles.First(roleWaitsOwner)),
		"device":    label(roles.First(roleWaitsDevice)),
		"done":      first("done"),
		"cancelled": first("cancelled"),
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

// Expand подставляет имена вместо токенов; неизвестная роль остаётся как есть.
// esc — экранировать ли имя для HTML.
func (n snMap) expand(s string, esc bool) string {
	if !strings.Contains(s, "{sn:") {
		return s
	}
	return snToken.ReplaceAllStringFunc(s, func(m string) string {
		v, ok := n[m[4:len(m)-1]]
		if !ok {
			return m
		}
		if esc {
			return template.HTMLEscapeString(v)
		}
		return v
	})
}

// Expand — строка с именами статусов без экранирования (для текстов вне HTML).
func (n snMap) Expand(s string) string { return n.expand(s, false) }

// fallbackNames — имена без процесса: подписи категорий из каталога.
func fallbackNames(lang string) snMap { return namesOfWorkflow(nil, lang) }

// namesOfProject — имена статусов процесса проекта ("" или неизвестный — процесс по умолчанию).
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
