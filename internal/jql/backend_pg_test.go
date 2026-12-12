//go:build pg && !ui

package jql

// Бэкенд тестов — Postgres (go test -tags pg; scripts/pg-test.sh поднимает
// контейнер и задаёт PG_TEST_URL — суперпользователь, нужен CREATE DATABASE).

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
