package app

import (
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// legacyStandardWorkflow — «Standard» как до миграции (без ready/review/qa и переходов).
func legacyStandardWorkflow(t testing.TB, s *store.Store) {
	t.Helper()
	store.FreeStandardWorkflow(t, s)
	if _, err := s.DB.Exec(`DELETE FROM workflow_statuses WHERE workflow_id = 1 AND key IN ('ready', 'review', 'qa')`); err != nil {
		t.Fatal(err)
	}
}
