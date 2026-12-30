package issue

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"time"
)

// RFC 6238 as authenticator apps read it: SHA-1, six digits, thirty seconds.
const (
	totpPeriod = 30
	totpDigits = 6
	// steps of clock drift accepted on each side
	totpDrift = 1
	totpBytes = 20
)

var secretEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func totpStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// TOTPCode is the code of the step that holds the moment.
func TOTPCode(secret []byte, t time.Time) string { return hotp(secret, totpStep(t)) }

func hotp(secret []byte, step int64) string {
	m := hmac.New(sha1.New, secret)
	binary.Write(m, binary.BigEndian, uint64(step))
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%0*d", totpDigits, (binary.BigEndian.Uint32(sum[off:])&0x7fffffff)%1_000_000)
}

// matchStep is the step whose code this is, among those the clock allows; only a step later than the last used counts.
func matchStep(secret []byte, code string, now time.Time, last int64) (int64, bool) {
	found, ok := int64(0), false
	for s := totpStep(now) - totpDrift; s <= totpStep(now)+totpDrift; s++ {
		if subtle.ConstantTimeCompare([]byte(hotp(secret, s)), []byte(code)) == 1 && s > last && !ok {
			found, ok = s, true
		}
	}
	return found, ok
}
