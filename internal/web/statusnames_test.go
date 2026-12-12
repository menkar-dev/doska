package web

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestStatusNamesResolver(t *testing.T) {
	wf := &workflow.Workflow{Statuses: []workflow.WStatus{
		{Key: "ice", Label: "Icebox", Category: "backlog"},
		{Key: "q", Label: "Queued", Category: "active", Queue: true},
		{Key: "go", Label: "Going", Category: "active"},
		{Key: "w1", Label: "Parked", Category: "waiting", WaitsOwner: true}, {Key: "go2", Label: "Going 2", Category: "active"},
		{Key: "shipped", Label: "Shipped", Category: "done"},
	}}
	n := workflow.NamesOfWorkflow(wf, i18n.LangEN)
	for role, want := range map[string]string{"backlog": "Icebox", "queue": "Queued", "active": "Going", "done": "Shipped", "owner": "Parked"} {
		if n[role] != want {
			t.Errorf("%s = %q, ждали %q", role, n[role], want)
		}
	}
	// Нет роли в процессе — подпись из каталога, а не пустая строка.
	if n["cancelled"] != i18n.Tr(i18n.LangEN, "cat.cancelled") || n["review"] != i18n.Tr(i18n.LangEN, "role.review") || n["device"] != i18n.Tr(i18n.LangEN, "role.waits_device") {
		t.Errorf("запасные имена: %v", n)
	}
	if got := n.Expand("Back to {sn:backlog}, then {sn:queue}; {sn:nope}"); got != "Back to Icebox, then Queued; {sn:nope}" {
		t.Errorf("Expand = %q", got)
	}
	if got := n.ExpandHTML("{sn:backlog}"); got != "Icebox" {
		t.Errorf("expand = %q", got)
	}
	// Единое правило: у роли берётся первый статус в порядке процесса.
	if n["active"] != "Going" {
		t.Errorf("active = %q", n["active"])
	}
	// «%» в имени не ломает формат: имя раскрывается до Sprintf, пользовательский аргумент не раскрывается.
	pct := i18n.Names{"backlog": "100% Done"}
	if got := i18n.TrWith(i18n.LangEN, "pl.drop", pct, "{sn:backlog}"); got != "Drop here to add to {sn:backlog} · 100% Done → {sn:queue}" {
		t.Errorf("trWith = %q", got)
	}
	if got := jsMessages(i18n.LangEN, []string{"/static/command.js"}, i18n.Names{"active": "100% Done"}); !strings.Contains(got, "100%% Done") {
		t.Errorf("jsMessages не удвоил %%: %s", got)
	}
	// Без процесса — запасные имена на языке запроса.
	if got := i18n.FallbackNames(i18n.LangRU)["backlog"]; got != i18n.Tr(i18n.LangRU, "cat.backlog") {
		t.Errorf("fallback ru = %q", got)
	}
}

// Пользовательский текст не проходит через раскрытие токенов: заголовок, описание и комментарий
// с «{sn:…}» показываются и отдаются редактору как есть.
func TestUserTextKeepsStatusTokens(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Title {sn:backlog}", "project": "infra",
		"description": "Desc {sn:queue} 100%", "author": "claude"}, 201)
	call(t, srv, "POST", "/api/tasks/1/comments", map[string]any{"author": "claude", "text": "Note {sn:done}"}, 201)
	for lang, path := range map[string]string{"en": "/t/1", "ru": "/t/1"} {
		_, body := i18nGet(t, srv, "", path, lang)
		for _, want := range []string{"Title {sn:backlog}", "Desc {sn:queue} 100%", "Note {sn:done}"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s %s: нет %q как есть", lang, path, want)
			}
		}
	}
	for _, path := range []string{"/", "/backlog?project=infra", "/search?jql=project+%3D+infra"} {
		if _, body := i18nGet(t, srv, "", path, "en"); !strings.Contains(body, "Title {sn:backlog}") {
			t.Errorf("%s: заголовок изменён", path)
		}
	}
}
