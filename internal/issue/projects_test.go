package issue

import "testing"

func TestDerivePrefix(t *testing.T) {
	taken := map[string]bool{}
	for key, want := range map[string]string{
		"taskboard": "TSK", "parent-app": "PA", "child-android": "CA", "infra": "INF",
		"release": "RLS", "research": "RSR", "protocol": "PRT", "tracker-backend": "TB",
	} {
		if got := DerivePrefix(key, taken); got != want {
			t.Errorf("%s → %s, ждали %s", key, got, want)
		}
	}
	if got := DerivePrefix("tb", taken); got != "TB2" {
		t.Errorf("занятый TB → %s, ждали TB2", got)
	}
	if got := DerivePrefix("9", map[string]bool{}); !rePrefix.MatchString(got) {
		t.Errorf("ключ из цифр → %q, не префикс", got)
	}
}
