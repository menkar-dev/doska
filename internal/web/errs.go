package web

import (
	"log"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The chosen language, else en. Accept-Language counts only with a token: a browser without the cookie would get
// Russian toasts on an English page.
func apiLang(r *http.Request) string {
	if l := chosenLang(r); l != "" {
		return l
	}
	if authOf(r) != viaBearer {
		return i18n.DefaultLng
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if l, _, _ := strings.Cut(tag, "-"); i18n.ValidLang(l) {
			return l
		}
	}
	return i18n.DefaultLng
}

// a request dropped by the client is no failure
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
