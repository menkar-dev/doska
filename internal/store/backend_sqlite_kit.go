//go:build !prod && (!pg || ui)

package store

import (
	"testing"
	"time"
)

func OpenMem(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	s, err := OpenStore(":memory:", archiveAfter)
	if err == nil {
		FreeStandardWorkflow(t, s)
	}
	return s, err
}

func SkipPG(t testing.TB, reason string) { t.Helper() }

func OpenFile(t testing.TB, path string, archiveAfter time.Duration, schemaBackupDir ...string) (*Store, error) {
	t.Helper()
	return OpenStore(path, archiveAfter, schemaBackupDir...)
}
