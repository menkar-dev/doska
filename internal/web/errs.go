package web

import (
	"log"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Кука tb_lang, иначе en; с токеном можно Accept-Language: у интерфейса браузер слал бы его сам и без куки давал русские тосты на английской странице.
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

// запрос, брошенный клиентом, — не сбой
func logFailure(r *http.Request, code int, err error) {
	if code != http.StatusInternalServerError || i18n.Abandoned(r.Context(), err) {
		return
	}
	log.Printf("ошибка: %v", err)
}

func logAccessFailure(r *http.Request, username string, err error) {
	if !i18n.Abandoned(r.Context(), err) {
		log.Printf("доступ пользователя %s: %v", username, err)
	}
}

func writeKey(w http.ResponseWriter, r *http.Request, status int, key string, a ...any) {
	if browserPath(r.URL.Path) {
		barePage(w, r, status, i18n.MsgText(langOf(r), key, a))
		return
	}
	writeJSON(w, status, map[string]any{"error": i18n.MsgText(apiLang(r), key, a), "code": key})
}
