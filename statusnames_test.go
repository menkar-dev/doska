package main

import (
	"regexp"
	"strings"
	"testing"
)

// Значения каталога не содержат имён статусов процесса по умолчанию: имя берётся из процесса токеном {sn:роль}.
// Запасные подписи — cat.* и role.*; DoR/DoD — не статусы.
var literalStatusName = regexp.MustCompile(`(?:^|[^\p{L}])(Backlog|To Do|In Progress|Code Review|Testing|Waiting for [Oo]wner|Waiting for [Dd]evice|Won't Do|Done|Бэклог|К выполнению|В работе|Ревью|Тестирование|Готово|Отменено)(?:[^\p{L}]|$)`)

func TestCatalogHasNoLiteralStatusNames(t *testing.T) {
	for lang, m := range catalogs {
		for k, v := range m {
			if k == "js.app.ack_cancelled" || k == "js.app.undone" { // отмена действия, не статус
				continue
			}
			if strings.HasPrefix(k, "cat.") || strings.HasPrefix(k, "role.") || strings.HasPrefix(k, "cl.") {
				continue
			}
			if loc := literalStatusName.FindStringSubmatch(v); loc != nil {
				t.Errorf("%s %s: зашито имя статуса %q в %q", lang, k, loc[1], v)
			}
		}
	}
}

func TestStatusNamesResolver(t *testing.T) {
	wf := &Workflow{Statuses: []WStatus{
		{Key: "ice", Label: "Icebox", Category: "backlog"},
		{Key: "q", Label: "Queued", Category: "active", Queue: true},
		{Key: "go", Label: "Going", Category: "active"},
		{Key: "w1", Label: "Parked", Category: "waiting"},
		{Key: "shipped", Label: "Shipped", Category: "done"},
	}}
	n := namesOfWorkflow(wf, langEN)
	for role, want := range map[string]string{"backlog": "Icebox", "queue": "Queued", "active": "Going", "waiting": "Parked", "done": "Shipped"} {
		if n[role] != want {
			t.Errorf("%s = %q, ждали %q", role, n[role], want)
		}
	}
	// Нет роли в процессе — подпись из каталога, а не пустая строка.
	if n["cancelled"] != tr(langEN, "cat.cancelled") || n["review"] != tr(langEN, "role.review") || n["owner"] != tr(langEN, "role.waits_owner") {
		t.Errorf("запасные имена: %v", n)
	}
	if got := n.Expand("Back to {sn:backlog}, then {sn:queue}; {sn:nope}"); got != "Back to Icebox, then Queued; {sn:nope}" {
		t.Errorf("Expand = %q", got)
	}
	if got := n.expand("{sn:backlog}", true); got != "Icebox" {
		t.Errorf("expand = %q", got)
	}
	// Два waiting-статуса — не одно имя на всю категорию.
	wf.Statuses = append(wf.Statuses, WStatus{Key: "w2", Label: "Stuck", Category: "waiting"})
	if got := namesOfWorkflow(wf, langEN)["waiting"]; got != tr(langEN, "cat.waiting") {
		t.Errorf("waiting при двух статусах = %q", got)
	}
	// Без процесса — запасные имена на языке запроса.
	if got := fallbackNames(langRU)["backlog"]; got != tr(langRU, "cat.backlog") {
		t.Errorf("fallback ru = %q", got)
	}
}

func TestStatusNamesProjectAndDefaultWorkflow(t *testing.T) {
	st, err := openMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	w, err := st.CreateWorkflow(ctx, WorkflowInput{Name: "Alt", Author: "test", Statuses: []WStatus{
		{Key: "ice", Label: "Icebox", Category: "backlog"},
		{Key: "doing", Label: "Doing", Category: "active"},
		{Key: "shipped", Label: "Shipped", Category: "done"},
	}})
	must(t, err)
	must(t, errOnly(st.CreateProject(ctx, ProjectInput{Key: "alt", WorkflowID: w.ID, Author: "test"})))
	if got := st.namesOfProject(ctx, "alt", langEN)["backlog"]; got != "Icebox" {
		t.Errorf("проект: %q", got)
	}
	def, _ := st.WorkflowOf(ctx, "")
	if got := st.namesOfProject(ctx, "", langEN)["backlog"]; got != def.FirstOf("backlog").Label {
		t.Errorf("процесс по умолчанию: %q", got)
	}
	// Неизвестный проект — процесс по умолчанию, а не падение.
	if got := st.namesOfProject(ctx, "nope", langEN)["backlog"]; got != def.FirstOf("backlog").Label {
		t.Errorf("неизвестный проект: %q", got)
	}
}
