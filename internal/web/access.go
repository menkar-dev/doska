package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/store"
)

// canAnyAuthor — правит и стирает чужие записи только администратор в интерфейсе.
func canAnyAuthor(r *http.Request) bool { return authOf(r) != viaBearer && store.IsAdmin(r.Context()) }
