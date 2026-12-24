package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

const langCookie = "tb_lang"

// jsPrefix — ключи с этим префиксом уезжают в браузер для скриптов.
const jsPrefix = "js."

// langOf — язык запроса: кука tb_lang, иначе английский. Accept-Language
// намеренно не смотрим: по решению владельца интерфейс английский, пока не
// выбрано обратное.
func langOf(r *http.Request) string {
	if ck, err := r.Cookie(langCookie); err == nil && i18n.ValidLang(ck.Value) {
		return ck.Value
	}
	return i18n.DefaultLng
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
func jsMessages(lang string, scripts []string, names i18n.Names) string {
	groups := jsGroups(scripts)
	m := map[string]string{}
	for _, l := range []string{i18n.DefaultLng, lang} {
		for k, v := range i18n.Catalogs[l] {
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
			m[k] = names.ExpandFmt(v)
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// T — перевод для шаблонов: {{$.Tr "nav.board"}}.
func (c common) Tr(key string, args ...any) string {
	return i18n.TrWith(c.Lang, key, c.names(), args...)
}

// OtherLang — язык, на который переключает кнопка в шапке.
func (c common) OtherLang() string {
	if c.Lang == i18n.LangEN {
		return i18n.LangRU
	}
	return i18n.LangEN
}

// OtherLangUpper — подпись кнопки: «RU» на английском интерфейсе и «EN» на русском.
func (c common) OtherLangUpper() string { return strings.ToUpper(c.OtherLang()) }

// JSON — каталог для скриптов (см. jsMessages).
func (c common) JSON() string { return jsMessages(c.Lang, c.Scripts, c.names()) }

// Date — календарная дата (ГГГГ-ММ-ДД) в формате языка: «Jan 2, 2006» / «02.01.2006».
func (c common) Date(d string) string {
	t, err := time.Parse(store.DateLayout, d)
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
	if lang == i18n.LangRU {
		return t.Format("02.01.2006")
	}
	return t.Format("Jan 2, 2006")
}

func formatStamp(lang string, t time.Time) string {
	if lang == i18n.LangRU {
		return t.Format("02.01.2006 15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// PageTitle — заголовок страницы: готовая строка Title (с именем проекта, задачи), иначе сообщение по TitleKey.
func (c common) PageTitle() string {
	if c.Title != "" {
		return c.Title
	}
	return i18n.TrWith(c.Lang, c.TitleKey, c.names())
}

// routesLang — POST /lang: запомнить язык в куке и вернуться на страницу.
// Только после входа; страница входа меняет язык своим параметром (GET /login?lang=).
func routesLang(mux Mux, secure func(*http.Request) bool) {
	mux.HandleFunc("POST /lang", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		setLang(w, r, r.PostFormValue("lang"), secure(r))
		http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
	})
}

func setLang(w http.ResponseWriter, r *http.Request, l string, secure bool) {
	if i18n.ValidLang(l) {
		http.SetCookie(w, &http.Cookie{Name: langCookie, Value: l, Path: "/",
			MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode, Secure: secure, HttpOnly: true})
	}
}
