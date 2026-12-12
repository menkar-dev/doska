package web

import (
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// apiLang — язык ответа API: как у страниц (кука tb_lang, иначе en), а запросы с токеном
// (REST) могут выбрать язык заголовком Accept-Language: браузер шлёт его сам и без куки
// получил бы русские тосты на английской странице.
func apiLang(r *http.Request) string {
	if ck, err := r.Cookie(langCookie); err == nil && i18n.ValidLang(ck.Value) {
		return ck.Value
	}
	if authOf(r) != viaBearer {
		return i18n.DefaultLng
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		switch {
		case tag == i18n.LangRU || strings.HasPrefix(tag, i18n.LangRU+"-"):
			return i18n.LangRU
		case tag == i18n.LangEN || strings.HasPrefix(tag, i18n.LangEN+"-"):
			return i18n.LangEN
		}
	}
	return i18n.DefaultLng
}

// writeKey — JSON-отказ без типизированной ошибки: статус, текст по ключу и сам ключ.
func writeKey(w http.ResponseWriter, r *http.Request, status int, key string, a ...any) {
	writeJSON(w, status, map[string]any{"error": i18n.MsgText(apiLang(r), key, a), "code": key})
}
