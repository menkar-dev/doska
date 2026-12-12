//go:build pg && !ui

package store

import (
	"os"
	"testing"
)

// Шаблонная база Postgres общая для тестов пакета: после прогона её надо убрать (app держит такой же TestMain).
func TestMain(m *testing.M) {
	code := m.Run()
	if PgTpl.Admin != nil {
		if PgTpl.Name != "" {
			PgTpl.Admin.Exec(`DROP DATABASE ` + PgTpl.Name + ` WITH (FORCE)`)
		}
		PgTpl.Admin.Close()
	}
	os.Exit(code)
}
