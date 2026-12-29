package store

import (
	"context"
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

func TestRewrittenRowsAreAnotherBase(t *testing.T) {
	st, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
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
