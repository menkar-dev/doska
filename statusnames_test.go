package main

import (
	"regexp"
	"strings"
	"testing"
)

// Значения каталога не содержат имён статусов процесса по умолчанию (и слов «бэклог»/«backlog» как
// места назначения): имя берётся из процесса токеном {sn:роль}. Запасные подписи — cat.*, role.*,
// подписи JSON API — api.*; DoR/DoD — не статусы.
var literalStatusName = regexp.MustCompile(`(?:^|[^\p{L}])(Done|Won't Do|Code Review|Testing|Waiting for [Oo]wner|Waiting for [Dd]evice|Готово|Отменено|Ревью|Тестирование|К выполнению)(?:[^\p{L}]|$)|(?i:(?:^|[^\p{L}])(backlog|to do|in progress|бэклог[а-я]*|в работе)(?:[^\p{L}]|$))`)
var snTokenInText = regexp.MustCompile(`\{(?:sn|place):[a-z:]+\}`)

// catalogAllow — ключи, где слово названо не как имя статуса: категория как слово движка,
// синтаксис команды, отмена действия, подсказка про «ждёт владельца».
var catalogAllow = map[string]bool{
	"bulk.take_hint": true, "bulk.sprint_hint": true, "bulk.state_hint": true, "set.st_wait_hint": true,
	"js.settings.queue_hint": true, "js.app.ack_cancelled": true, "js.app.undone": true,
	"meta.subtasks_hint": true, "iss.prog": true, "brd.done_pct": true, "st.done_pct": true,
	// Ошибки сервера: backlog здесь — значение параметра API или категория, а «бэклог» — понятие,
	// а не имя статуса процесса.
	// Имя страницы общего бэклога (владелец 10.12), не статуса процесса.
	// Единственный источник названия места «общий бэклог» (токен {place:backlog}), не имя статуса процесса.
	"place.backlog": true, "place.backlog.mid": true, "place.backlog.gen": true, "place.backlog.acc": true, "place.backlog.prep": true,
	// То же слово — имя места «общий бэклог» (панель на доске, страница, планирование), не статуса.
	"js.go.l": true, "js.help.plan_remove": true, "bulk.remove_sprint_hint": true, "bl.backlog": true, "bl.empty": true, "spr.remove_hint": true, "spr.backlog_of_hint": true, "spr.plan_hint": true, "spr.to_backlog": true, "spr.empty_planned": true, "spr.backlog": true, "brd.backlog": true, "brd.bl_jql_hint": true, "brd.bl_jql_ph": true, "brd.bl_jql_aria": true, "brd.bl_empty": true, "brd.bl_open": true, "pl.backlog": true, "pl.proj_filter_hint": true, "pl.bl_empty": true, "pl.rm_hint": true, "pl.rm": true, "pl.sprint_empty": true, "hint.backlog": true, "js.app.in_backlog": true, "js.app.sprint_in_use": true, "js.app.left_sprint": true, "js.app.bs_back": true, "js.app.in_backlog_suffix": true, "js.plan.left": true, "js.plan.n_back": true, "set.board_hint": true,
	"err.plan.move_to_sprint": true, "err.wf.need_backlog": true, "err.sprint.hint_base": true,
	"err.sprint.delete_confirm": true, "err.sprint.no_planned": true, "err.project.archive_confirm": true,
	"err.jql.category": true, "err.sprint.nothing_to_do": true, "err.wf.status_category": true,
	"err.settings.show_backlog": true, "err.sprint.no_way_back": true, "err.rank.not_backlog": true,
	"err.sprint.not_planned": true, "err.task.create_backlog": true,
	"hint.cmd_sprint": true, "hint.dod": true,
	// События журнала: бэклог — место в очереди, а не имя статуса.
	"ev.v.backlog": true, "ev.backlog_before": true, "ev.backlog_after": true, "au.sprint_deleted": true,
	"au.board_settings": true, "au.sp_to_backlog": true,
}

func TestCatalogHasNoLiteralStatusNames(t *testing.T) {
	for lang, m := range catalogs {
		for k, v := range m {
			if catalogAllow[k] || strings.HasPrefix(k, "cat.") || strings.HasPrefix(k, "role.") ||
				strings.HasPrefix(k, "api.") || strings.HasPrefix(k, "cl.") {
				continue
			}
			if loc := literalStatusName.FindString(snTokenInText.ReplaceAllString(v, "")); loc != "" {
				t.Errorf("%s %s: зашито имя статуса %q в %q", lang, k, strings.TrimSpace(loc), v)
			}
		}
	}
}

func TestStatusNamesResolver(t *testing.T) {
	wf := &Workflow{Statuses: []WStatus{
		{Key: "ice", Label: "Icebox", Category: "backlog"},
		{Key: "q", Label: "Queued", Category: "active", Queue: true},
		{Key: "go", Label: "Going", Category: "active"},
		{Key: "w1", Label: "Parked", Category: "waiting", WaitsOwner: true}, {Key: "go2", Label: "Going 2", Category: "active"},
		{Key: "shipped", Label: "Shipped", Category: "done"},
	}}
	n := namesOfWorkflow(wf, langEN)
	for role, want := range map[string]string{"backlog": "Icebox", "queue": "Queued", "active": "Going", "done": "Shipped", "owner": "Parked"} {
		if n[role] != want {
			t.Errorf("%s = %q, ждали %q", role, n[role], want)
		}
	}
	// Нет роли в процессе — подпись из каталога, а не пустая строка.
	if n["cancelled"] != tr(langEN, "cat.cancelled") || n["review"] != tr(langEN, "role.review") || n["device"] != tr(langEN, "role.waits_device") {
		t.Errorf("запасные имена: %v", n)
	}
	if got := n.Expand("Back to {sn:backlog}, then {sn:queue}; {sn:nope}"); got != "Back to Icebox, then Queued; {sn:nope}" {
		t.Errorf("Expand = %q", got)
	}
	if got := n.expandHTML("{sn:backlog}"); got != "Icebox" {
		t.Errorf("expand = %q", got)
	}
	// Единое правило: у роли берётся первый статус в порядке процесса.
	if n["active"] != "Going" {
		t.Errorf("active = %q", n["active"])
	}
	// «%» в имени не ломает формат: имя раскрывается до Sprintf, пользовательский аргумент не раскрывается.
	pct := snMap{"backlog": "100% Done"}
	if got := trWith(langEN, "pl.drop", pct, "{sn:backlog}"); got != "Drop here to add to {sn:backlog} · 100% Done → {sn:queue}" {
		t.Errorf("trWith = %q", got)
	}
	if got := jsMessages(langEN, []string{"/static/command.js"}, snMap{"active": "100% Done"}); !strings.Contains(got, "100%% Done") {
		t.Errorf("jsMessages не удвоил %%: %s", got)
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

// {place:…} берёт название места из ключей place.*: форма, затем mid, затем основное имя; правка ключа меняет все строки.
func TestPlaceTokenExpandsFromCatalog(t *testing.T) {
	old := map[string]string{}
	for k, v := range catalogs["ru"] {
		if strings.HasPrefix(k, "place.") {
			old[k] = v
		}
	}
	defer func() {
		for k, v := range old {
			catalogs["ru"][k] = v
		}
	}()
	n := fallbackNames(langRU)
	if got := n.Expand("В {place:backlog:prep} пусто; из {place:backlog:gen}; {place:backlog:acc}; {place:backlog:zzz}; {place:backlog}"); got != "В бэклоге пусто; из бэклога; бэклог; бэклог; Бэклог" {
		t.Errorf("ru: %q", got)
	}
	if got := fallbackNames(langEN).Expand("to {place:backlog:acc}, {place:backlog}"); got != "to Backlog, Backlog" {
		t.Errorf("en: %q", got)
	}
	catalogs["ru"]["place.backlog.gen"] = "пула"
	catalogs["ru"]["place.backlog"] = "Пул"
	if got := fallbackNames(langRU).Expand("{place:backlog:gen} {place:backlog}"); got != "пула Пул" {
		t.Errorf("после правки ключа: %q", got)
	}
	if got := tr(langRU, "nav.backlog"); got != "Пул" {
		t.Errorf("меню не повторило ключ: %q", got)
	}
}
