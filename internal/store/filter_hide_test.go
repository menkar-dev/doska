package store

import "testing"

func TestHideStatuses(t *testing.T) {
	// 1 is seen, 2 is hidden, 3 is hidden with a seen twin 4, 9 is deleted
	sight := func(id int64) (int64, bool) {
		v, ok := map[int64]int64{1: 1, 2: 0, 3: 4, 4: 4}[id]
		return v, ok
	}
	got := hideStatuses("status in (#1, #2:name, #3/9) AND cf_env = #opt:prod", sight)
	if want := "status in (#1, #0:name, #4/9) AND cf_env = #opt:prod"; got != want {
		t.Errorf("%q", got)
	}
}
