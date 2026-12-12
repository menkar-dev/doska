package app

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Каталог сообщений на язык лежит в web/i18n/<язык>.json. Английский — источник ключей:
// русский обязан содержать тот же набор (TestI18nCatalogParity).

const (
	langEN     = "en"
	langRU     = "ru"
	defaultLng = langEN
	langCookie = "tb_lang"
	// jsPrefix — ключи с этим префиксом уезжают в браузер для скриптов.
	jsPrefix = "js."
)

// langs — поддерживаемые языки в порядке показа.
var langs = []string{langEN, langRU}

//go:embed web/i18n
var catalogFS embed.FS

var catalogs = loadCatalogs()

func loadCatalogs() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, l := range langs {
		raw, err := catalogFS.ReadFile("web/i18n/" + l + ".json")
		if err != nil {
			panic("каталог сообщений " + l + ": " + err.Error())
		}
		m := map[string]string{}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic("каталог сообщений " + l + ": " + err.Error())
		}
		out[l] = m
	}
	return out
}

func validLang(l string) bool { return l == langEN || l == langRU }

// langOf — язык запроса: кука tb_lang, иначе английский. Accept-Language
// намеренно не смотрим: по решению владельца интерфейс английский, пока не
// выбрано обратное.
func langOf(r *http.Request) string {
	if ck, err := r.Cookie(langCookie); err == nil && validLang(ck.Value) {
		return ck.Value
	}
	return defaultLng
}

// trMissing — крючок тестов: зовётся с ключом, которого нет ни в одном каталоге. В работе — nil.
var trMissing func(key string)

// tr — сообщение по ключу с запасными именами статусов: для JSON и текстов вне страниц.
// Страницы берут trWith с именами своего процесса.
func tr(lang, key string, args ...any) string {
	var names snMap
	if hasNameToken(rawTr(lang, key)) {
		names = fallbackNames(lang)
	}
	return trWith(lang, key, names, args...)
}

// rawTr — строка каталога как есть, токены имён статусов не раскрыты.
func rawTr(lang, key string) string {
	s, ok := catalogs[lang][key]
	if !ok {
		if s, ok = catalogs[defaultLng][key]; !ok {
			if trMissing != nil {
				trMissing(key)
			}
			return key
		}
	}
	return s
}

// trWith — сообщение по ключу; names раскрываются в строке каталога ДО подстановки args через fmt.Sprintf
// (%s, %d): пользовательский аргумент с токеном не раскрывается, имя с «%» не ломает формат.
// Указатели на числа разыменовываются (nil — 0): шаблон передаёт поле как есть, и *int
// иначе печатался бы адресом памяти — обычным числом, которое не ловит ни %!, ни глаз.
func trWith(lang, key string, names snMap, args ...any) string {
	s := rawTr(lang, key)
	if len(args) == 0 {
		return names.Expand(s)
	}
	s = names.expandFmt(s)
	for i, a := range args {
		switch p := a.(type) {
		case *int:
			args[i] = derefInt(p)
		case *int64:
			if p == nil {
				args[i] = int64(0)
			} else {
				args[i] = *p
			}
		case *float64:
			if p == nil {
				args[i] = 0.0
			} else {
				args[i] = *p
			}
		}
	}
	return fmt.Sprintf(s, args...)
}

// pluralForm — категория множественного числа: en one/other, ru one/few/many.
func pluralForm(lang string, n int) string {
	if n < 0 {
		n = -n
	}
	if lang == langRU {
		switch m10, m100 := n%10, n%100; {
		case m10 == 1 && m100 != 11:
			return "one"
		case m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14):
			return "few"
		}
		return "many"
	}
	if n == 1 {
		return "one"
	}
	return "other"
}

// trnWith — сообщение по ключу key.<форма>, форма выбирается по n; n подставляется первым аргументом.
func trnWith(lang, key string, names snMap, n any, args ...any) string {
	var c int
	switch v := n.(type) {
	case int:
		c = v
	case int64:
		c = int(v)
	case *int:
		c = derefInt(v)
	}
	k := key + "." + pluralForm(lang, c)
	if _, ok := catalogs[lang][k]; !ok {
		lang = defaultLng
		k = key + "." + pluralForm(lang, c)
	}
	return trWith(lang, k, names, append([]any{c}, args...)...)
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// jsAlways — группы ключей, нужные каждой странице: общий app.js и клавиши (keys.js).
var jsAlways = []string{"js.app.", "js.keys.", "js.go.", "js.help.", "js.jqlsuggest.", "js.command."}

// jsGroups — префиксы ключей страницы: общие плюс по одному на подключённый скрипт
// («/static/plan.js» — js.plan.).
func jsGroups(scripts []string) []string {
	out := append([]string(nil), jsAlways...)
	for _, s := range scripts {
		name := strings.TrimSuffix(s[strings.LastIndex(s, "/")+1:], ".js")
		out = append(out, jsPrefix+name+".")
	}
	return out
}

// jsMessages — ключи js.* выбранного языка (с откатом на английский) одним
// JSON-ом для data-атрибута страницы: скрипты читают его, inline-кода нет.
func jsMessages(lang string, scripts []string, names snMap) string {
	groups := jsGroups(scripts)
	m := map[string]string{}
	for _, l := range []string{defaultLng, lang} {
		for k, v := range catalogs[l] {
			for _, g := range groups {
				if strings.HasPrefix(k, g) {
					m[k] = v
					break
				}
			}
		}
	}
	if names != nil {
		for k, v := range m {
			m[k] = names.expandFmt(v)
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// T — перевод для шаблонов: {{$.Tr "nav.board"}}.
func (c common) Tr(key string, args ...any) string { return trWith(c.Lang, key, c.names(), args...) }

// OtherLang — язык, на который переключает кнопка в шапке.
func (c common) OtherLang() string {
	if c.Lang == langEN {
		return langRU
	}
	return langEN
}

// OtherLangUpper — подпись кнопки: «RU» на английском интерфейсе и «EN» на русском.
func (c common) OtherLangUpper() string { return strings.ToUpper(c.OtherLang()) }

// JSON — каталог для скриптов (см. jsMessages).
func (c common) JSON() string { return jsMessages(c.Lang, c.Scripts, c.names()) }

// Date — календарная дата (ГГГГ-ММ-ДД) в формате языка: «Jan 2, 2006» / «02.01.2006».
func (c common) Date(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return d
	}
	return formatDate(c.Lang, t)
}

// Stamp — момент времени (RFC3339) в местном часовом поясе, в формате языка.
func (c common) Stamp(v string) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return v
	}
	return formatStamp(c.Lang, t.Local())
}

func formatDate(lang string, t time.Time) string {
	if lang == langRU {
		return t.Format("02.01.2006")
	}
	return t.Format("Jan 2, 2006")
}

func formatStamp(lang string, t time.Time) string {
	if lang == langRU {
		return t.Format("02.01.2006 15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// PageTitle — заголовок страницы: готовая строка Title (с именем проекта, задачи), иначе сообщение по TitleKey.
func (c common) PageTitle() string {
	if c.Title != "" {
		return c.Title
	}
	return trWith(c.Lang, c.TitleKey, c.names())
}

// routesLang — POST /lang: запомнить язык в куке и вернуться на страницу.
// Открыт без токена: переключатель нужен и на странице входа.
func routesLang(mux *http.ServeMux, secure func(*http.Request) bool) {
	mux.HandleFunc("POST /lang", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if l := r.PostFormValue("lang"); validLang(l) {
			http.SetCookie(w, &http.Cookie{Name: langCookie, Value: l, Path: "/",
				MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode, Secure: secure(r), HttpOnly: true})
		}
		http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
	})
}
