package web

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

const langCookie = "tb_lang"

// уезжают в браузер для скриптов
const jsPrefix = "js."

// Accept-Language намеренно не смотрим: интерфейс английский, пока не выбрано обратное.
func langOf(r *http.Request) string {
	return cmp.Or(chosenLang(r), i18n.DefaultLng)
}

type userLangKey struct{}

// chosenLang: of the signed-in person, else of this browser; empty — nobody chose.
func chosenLang(r *http.Request) string {
	if l, _ := r.Context().Value(userLangKey{}).(string); i18n.ValidLang(l) {
		return l
	}
	if ck, err := r.Cookie(langCookie); err == nil && i18n.ValidLang(ck.Value) {
		return ck.Value
	}
	return ""
}

var jsAlways = []string{"js.app.", "js.keys.", "js.go.", "js.help.", "js.jqlsuggest.", "js.command."}

// общие плюс по группе на скрипт («/static/plan.js» — js.plan.)
func jsGroups(scripts []string) []string {
	out := append([]string(nil), jsAlways...)
	for _, s := range scripts {
		name := strings.TrimSuffix(s[strings.LastIndex(s, "/")+1:], ".js")
		out = append(out, jsPrefix+name+".")
	}
	return out
}

// одним JSON в data-атрибуте: inline-кода нет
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

func (c common) Tr(key string, args ...any) string {
	return i18n.TrWith(c.Lang, key, c.names(), args...)
}

// LangOption is a language in the switch.
type LangOption struct {
	Code, Upper string
	On          bool
}

func langOptions(lang string) []LangOption {
	var out []LangOption
	for _, l := range i18n.Langs {
		out = append(out, LangOption{l, strings.ToUpper(l), l == lang})
	}
	return out
}

func otherLangs(lang string) []LangOption {
	return slices.DeleteFunc(langOptions(lang), func(o LangOption) bool { return o.On })
}

func (c common) Langs() []LangOption { return langOptions(c.Lang) }

func (c common) OtherLangs() []LangOption { return otherLangs(c.Lang) }

func (c common) LangUpper() string { return strings.ToUpper(c.Lang) }

func (c common) JSON() string { return jsMessages(c.Lang, c.Scripts, c.names()) }

func (c common) Date(d string) string {
	t, err := time.Parse(store.DateLayout, d)
	if err != nil {
		return d
	}
	return formatDate(c.Lang, t)
}

func (c common) Stamp(v string) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return v
	}
	return formatStamp(c.Lang, t.Local())
}

// 31.12.2026 in Russian and Kazakh
func dayFirst(lang string) bool { return lang != i18n.LangEN }

func formatDate(lang string, t time.Time) string {
	if dayFirst(lang) {
		return t.Format("02.01.2006")
	}
	return t.Format("Jan 2, 2006")
}

func formatStamp(lang string, t time.Time) string {
	if dayFirst(lang) {
		return t.Format("02.01.2006 15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// Title, иначе сообщение по TitleKey
func (c common) PageTitle() string {
	if c.Title != "" {
		return c.Title
	}
	return i18n.TrWith(c.Lang, c.TitleKey, c.names())
}

// только после входа; страница входа меняет язык своим параметром (GET /login?lang=)
func (c Config) routesLang(mux Mux) {
	mux.HandleFunc("POST /lang", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		l := r.PostFormValue("lang")
		if i18n.ValidLang(l) && authOf(r) == viaCookie {
			if err := c.auth.SetLang(r.Context(), l); err != nil {
				uiErr(w, r, err)
				return
			}
		}
		setLang(w, r, l, c.secure(r)) // for the sign-in page
		http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
	})
}

func setLang(w http.ResponseWriter, r *http.Request, l string, secure bool) {
	if i18n.ValidLang(l) {
		http.SetCookie(w, &http.Cookie{Name: langCookie, Value: l, Path: "/",
			MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode, Secure: secure, HttpOnly: true})
	}
}
