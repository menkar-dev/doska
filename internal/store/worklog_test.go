package store

import (
	"testing"
)

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]int{
		"1h 30m": 90, "1h30m": 90, "90m": 90, "1.5h": 90, "1,5": 90, "2": 120, "45 мин": 45,
		"2ч": 120, "1 час": 60, "3 часа": 180, "1d": 480, "1дн": 480, "1д 1ч": 540, "15min": 15,
	} {
		got, err := parseDuration(in)
		if err != nil || got != want {
			t.Errorf("%q → %d %v, ждали %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "1x", "0", "25h", "1h abc", "-1h"} {
		if _, err := parseDuration(bad); err == nil {
			t.Errorf("%q принято", bad)
		}
	}
}
