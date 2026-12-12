package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/i18n"
)

// reqLang кладёт язык ответа в контекст запроса: по нему store собирает тексты журнала.
// Ставится внутри requireAuth — apiLang читает способ входа из контекста.
func reqLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(i18n.WithLang(r.Context(), apiLang(r))))
	})
}
