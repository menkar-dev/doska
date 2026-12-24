package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

func settle(t *testing.T, s *Store, want bool) {
	t.Helper()
	got, err := issue.SettleLaunch(context.Background(), s.UserUnits(), s.Now())
	if err != nil || got != want {
		t.Fatalf("восстановлена: %v, ждали %v (%v)", got, want, err)
	}
}

// Снимок доски узнаётся как копия, исходная база — нет.
func TestSnapshotIsKnownAsCopy(t *testing.T) {
	st, dir := FileStore(t, 1)
	settle(t, st, false)
	b, err := NewBackups(st, dir, 3).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settle(t, st, false)
	copied, err := OpenFile(t, filepath.Join(dir, b.File), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	settle(t, copied, true)
	settle(t, copied, false)
}

// Те же строки, записанные заново (pg_restore, перенос), — уже другая база.
func TestRewrittenRowsAreAnotherBase(t *testing.T) {
	st, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.Dialect.name() != "postgres" {
		t.Skip("SQLite узнаёт копию по отметке в снимке")
	}
	settle(t, st, false)
	settle(t, st, false)
	for _, q := range []string{`CREATE TABLE kept AS SELECT * FROM launch_home`, `DELETE FROM launch_home`, `INSERT INTO launch_home SELECT * FROM kept`} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	settle(t, st, true)
	settle(t, st, false)
}
