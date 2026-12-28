//go:build pg && !ui

package store

import (
	"os"
	"testing"
)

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
