//go:build !pg

package main

// Бэкенд тестов по умолчанию — SQLite (go test ./...). Postgres — go test -tags pg
// (scripts/pg-test.sh), см. backend_pg_test.go.

import (
	"testing"
	"time"
)

const testBackendPG = false

// openMem открывает свежую пустую доску: SQLite в памяти.
func openMem(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	return OpenStore(":memory:", archiveAfter)
}

// skipPG пропускает тест на Postgres; на SQLite — ничего не делает.
func skipPG(t testing.TB, reason string) { t.Helper() }

// openFile открывает доску в файле SQLite (тесты, которым нужен файл: снимки, перезапуск, миграции).
func openFile(t testing.TB, path string, archiveAfter time.Duration, schemaBackupDir ...string) (*Store, error) {
	t.Helper()
	return OpenStore(path, archiveAfter, schemaBackupDir...)
}
