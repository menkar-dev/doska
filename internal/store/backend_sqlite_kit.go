//go:build testkit && (!pg || ui)

package store

import (
	"testing"
	"time"
)

// OpenMem открывает свежую пустую доску: SQLite в памяти.
func OpenMem(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	s, err := OpenStore(":memory:", archiveAfter)
	if err == nil {
		FreeStandardWorkflow(t, s)
	}
	return s, err
}

// SkipPG пропускает тест на Postgres; на SQLite — ничего не делает.
func SkipPG(t testing.TB, reason string) { t.Helper() }

// OpenFile открывает доску в файле SQLite (тесты, которым нужен файл: снимки, перезапуск, миграции).
func OpenFile(t testing.TB, path string, archiveAfter time.Duration, schemaBackupDir ...string) (*Store, error) {
	t.Helper()
	return OpenStore(path, archiveAfter, schemaBackupDir...)
}
