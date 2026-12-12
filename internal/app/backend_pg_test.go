//go:build pg && !ui

package app

import (
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/menkar-dev/doska/internal/store"
)

func TestMain(m *testing.M) {
	code := m.Run()
	if store.PgTpl.Admin != nil {
		if store.PgTpl.Name != "" {
			store.PgTpl.Admin.Exec(`DROP DATABASE ` + store.PgTpl.Name + ` WITH (FORCE)`)
		}
		store.PgTpl.Admin.Close()
	}
	os.Exit(code)
}
