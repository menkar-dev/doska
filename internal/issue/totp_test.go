package issue

import (
	"testing"
	"time"
)

// Appendix B of RFC 6238, the SHA-1 rows, cut to six digits.
func TestTOTPVectorsOfTheRFC(t *testing.T) {
	secret := []byte("12345678901234567890")
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := TOTPCode(secret, time.Unix(at, 0)); got != want {
			t.Errorf("%d: %s, want %s", at, got, want)
		}
	}
}

func TestTOTPTakesOneStepOfDriftAndEachStepOnce(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1_000_000_000, 0)
	step := totpStep(now)
	for shift := -3; shift <= 3; shift++ {
		code := TOTPCode(secret, now.Add(time.Duration(shift)*30*time.Second))
		got, ok := matchStep(secret, code, now, 0)
		if want := shift >= -1 && shift <= 1; ok != want || ok && got != step+int64(shift) {
			t.Errorf("shift %d: %v %d", shift, ok, got-step)
		}
	}
	for _, last := range []int64{step, step + 1} {
		if _, ok := matchStep(secret, TOTPCode(secret, now), now, last); ok {
			t.Errorf("a step at or before the last used one passed (last %d)", last-step)
		}
	}
}
