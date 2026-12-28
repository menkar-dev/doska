package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/i18n"
)

// внутри requireAuth: apiLang читает способ входа из контекста
func reqLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(i18n.WithLang(r.Context(), apiLang(r))))
	})
}
