package store

import (
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

func ExportOpenTest(t testing.TB) (*Store, error) { return openMemSeeded(t, 0) }

func ExportQuickRepo(s *Store, q Querier) issue.QuickRepo {
	return quickRepo{filterRepo{q: q, dialect: s.Dialect, now: time.Now}}
}

func ExportTaskRepo(s *Store, q Querier) issue.TaskRepo {
	r := s.taskRepo()
	r.q = q
	return r
}
