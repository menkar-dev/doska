package store

import (
	"context"
	"testing"
)

func TestTheDailyCopyRefreshesTheStatistics(t *testing.T) {
	ctx := context.Background()
	s, dir := FileStore(t, 2)
	MustExec(t, s.DB, `INSERT INTO task_links(kind, src, dst, created_at) SELECT 'blocks', MIN(id), MAX(id), '2026-12-29T00:00:00.000Z' FROM tasks`)
	b := NewBackups(s, dir, 3)
	b.runDue(ctx)
	if st := b.Status(); st == nil || !st.OK {
		t.Fatalf("the copy: %+v", st)
	}
	for _, table := range []string{"tasks", "task_links"} {
		var n int
		Must(t, s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_stat1 WHERE tbl = ?`, table).Scan(&n))
		if n == 0 {
			t.Errorf("no statistics for %s", table)
		}
	}
	MustExec(t, s.DB, `DELETE FROM sqlite_stat1`)
	b.runDue(ctx)
	var n int
	Must(t, s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_stat1`).Scan(&n))
	if n != 0 {
		t.Error("refreshed again before the next copy is due")
	}
}
