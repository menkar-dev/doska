package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// newTestHandler собирает сервис сам: в приложении его строит app, тестам хватает хранилища.
func newTestHandler(st *store.Store, bk *store.Backups, cfg Config) (http.Handler, error) {
	return NewHandler(st, service.New(st), bk, cfg)
}
