package i18n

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
	// Единственный источник названия места «общий бэклог» (токен {place:backlog}), не имя статуса процесса.
	"place.backlog": true, "place.backlog.mid": true, "place.backlog.gen": true, "place.backlog.acc": true, "place.backlog.prep": true,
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
	for lang, m := range Catalogs {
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

// {place:…} берёт название места из ключей place.*: форма, затем mid, затем основное имя; правка ключа меняет все строки.
func TestPlaceTokenExpandsFromCatalog(t *testing.T) {
	old := map[string]string{}
	for k, v := range Catalogs["ru"] {
		if strings.HasPrefix(k, "place.") {
			old[k] = v
		}
	}
	defer func() {
		for k, v := range old {
			Catalogs["ru"][k] = v
		}
	}()
	n := FallbackNames(LangRU)
	if got := n.Expand("В {place:backlog:prep} пусто; из {place:backlog:gen}; {place:backlog:acc}; {place:backlog:zzz}; {place:backlog}"); got != "В бэклоге пусто; из бэклога; бэклог; бэклог; Бэклог" {
		t.Errorf("ru: %q", got)
	}
	if got := FallbackNames(LangEN).Expand("to {place:backlog:acc}, {place:backlog}"); got != "to Backlog, Backlog" {
		t.Errorf("en: %q", got)
	}
	Catalogs["ru"]["place.backlog.gen"] = "пула"
	Catalogs["ru"]["place.backlog"] = "Пул"
	if got := FallbackNames(LangRU).Expand("{place:backlog:gen} {place:backlog}"); got != "пула Пул" {
		t.Errorf("после правки ключа: %q", got)
	}
	if got := Tr(LangRU, "nav.backlog"); got != "Пул" {
		t.Errorf("меню не повторило ключ: %q", got)
	}
}
