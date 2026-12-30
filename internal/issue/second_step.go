package issue

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	// how long a right password waits for the code
	PendingTTL = 5 * time.Minute
	// a pending sign-in is a row of sessions with an id that is not hex: it ends with all sessions of the person
	pendingPrefix = "p"

	recoveryCodes = 10
	recoveryBytes = 10

	// wrong six-digit codes in a row before the first pause
	freeWrongCodes = 5
	// wrong codes after which a pending sign-in ends
	pendingWrongCodes = 5
)

// the pauses after the fifth wrong code in a row, the sixth and so on; the last one repeats
var codePauses = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

var (
	// ErrSecondStep: a password alone opens no session for this account.
	ErrSecondStep = errors.New("second step required")
	// ErrNoPending: the time for the code ran out, or the pending sign-in ended.
	ErrNoPending = errors.New("no pending sign-in")
	ErrBadCode   = i18n.Invalid("err.second.code")
	// ErrPendingSpent: too many wrong codes, the password is asked again.
	ErrPendingSpent = i18n.Invalid("err.second.spent")
)

func secondScope(userID int64) string { return "totp:" + strconv.FormatInt(userID, 10) }

func sealSecret(key string, userID int64, secret []byte) (string, error) {
	if key == "" {
		return "", i18n.Invalid("err.second.no_key")
	}
	return sealWith(secondDomain, key, secondScope(userID), secret)
}

func openSecret(key string, s SecondStep) ([]byte, error) {
	if key == "" {
		return nil, i18n.Invalid("err.second.no_key")
	}
	b, err := openWith(secondDomain, key, secondScope(s.UserID), s.Secret)
	if err != nil {
		return nil, i18n.Invalid("err.second.other_key")
	}
	return b, nil
}

const secondDomain = "doska-second-step-v1:"

// SecondStepOn tells whether a password alone is not enough for the account.
func SecondStepOn(ctx context.Context, r SecondStepRepo, userID int64) (bool, error) {
	s, found, err := r.SecondStepOf(ctx, userID)
	return found && s.Enabled, err
}

// MustEnroll, where the board requires the second step from administrators: this one has none. An account without
// a password cannot turn it on and is left out.
func MustEnroll(ctx context.Context, r SecondStepRepo, u *User) (bool, error) {
	if u == nil || u.Kind == KindAgent || !u.HasPassword || !GlobalAdmin(u.Role, u.Kind) {
		return false, nil
	}
	on, err := SecondStepOn(ctx, r, u.ID)
	return !on && err == nil, err
}

// Enrollment is what the person puts into the authenticator.
type Enrollment struct {
	Secret string
	URI    string
}

// StartSecondStep makes a new secret that waits for its first code. The password is checked by the caller.
func StartSecondStep(ctx context.Context, units UserUnits, key string, u *User) (Enrollment, error) {
	secret := make([]byte, totpBytes)
	if _, err := rand.Read(secret); err != nil {
		return Enrollment{}, err
	}
	sealed, err := sealSecret(key, u.ID, secret)
	if err != nil {
		return Enrollment{}, err
	}
	err = units.Write(ctx, func(w UserUnit) error {
		ok, err := w.SecondStepTx().PutPendingSecret(ctx, u.ID, sealed)
		if err == nil && !ok {
			return i18n.Conflict("err.second.already_on")
		}
		return err
	})
	text := secretEncoding.EncodeToString(secret)
	return Enrollment{Secret: text, URI: "otpauth://totp/Doska:" + url.PathEscape(u.Username) + "?secret=" + text + "&issuer=Doska"}, err
}

// ConfirmSecondStep turns the second step on by a code of the pending secret and returns the recovery codes,
// the only time they exist in the clear. Every other session of the person ends.
func ConfirmSecondStep(ctx context.Context, units UserUnits, key string, u *User, keepSession, code string, now time.Time) ([]string, error) {
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = units.Write(ctx, func(w UserUnit) error {
		tx := w.SecondStepTx()
		s, found, err := tx.SecondStepOf(ctx, u.ID)
		if err != nil {
			return err
		}
		if !found {
			return i18n.Conflict("err.second.not_started")
		}
		if s.Enabled {
			return i18n.Conflict("err.second.already_on")
		}
		secret, err := openSecret(key, s)
		if err != nil {
			return err
		}
		step, ok := matchStep(secret, normCode(code), now, s.LastStep)
		if !ok {
			return ErrBadCode
		}
		if ok, err = tx.EnableSecondStep(ctx, u.ID, s.Secret, step); err != nil || !ok {
			return orBadCode(err)
		}
		if err := tx.ReplaceRecoveryCodes(ctx, u.ID, hashes); err != nil {
			return err
		}
		if err := w.SessionTx().DeleteOtherUserSessions(ctx, u.ID, keepSession); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "user:"+u.Username, Ev("au.second_on", u.Username))
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func orBadCode(err error) error {
	if err != nil {
		return err
	}
	return ErrBadCode
}

func normCode(v string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(v)))
}

// useCode spends a code of the authenticator or a recovery code; either works once. A refusal comes back in
// refused with no error: the count of wrong codes has to be committed with it.
func useCode(ctx context.Context, w UserUnit, key string, u *User, code string, now time.Time) (refused, err error) {
	tx := w.SecondStepTx()
	s, found, err := tx.LockSecondStep(ctx, u.ID)
	if err != nil || !found || !s.Enabled {
		return ErrBadCode, err
	}
	code = normCode(code)
	// recovery codes are long enough not to be paused, so their owner always has a way in
	if len(code) != totpDigits {
		ok, err := tx.UseRecoveryCode(ctx, u.ID, recoveryHash(code))
		if err != nil || !ok {
			return ErrBadCode, err
		}
		if err := tx.ForgetWrongCodes(ctx, u.ID); err != nil {
			return nil, err
		}
		return nil, w.Audit(ctx, u.Author, "user:"+u.Username, Ev("au.second_recovery_used", u.Username))
	}
	if wait := s.PausedUntil.Sub(now); wait > 0 {
		return i18n.Invalid("err.second.paused", int((wait+time.Minute-1)/time.Minute)), nil
	}
	secret, err := openSecret(key, s)
	if err != nil {
		return nil, err
	}
	step, ok := matchStep(secret, code, now, s.LastStep)
	if ok {
		if ok, err = tx.UseStep(ctx, u.ID, step); err != nil {
			return nil, err
		}
	}
	if ok {
		return nil, tx.ForgetWrongCodes(ctx, u.ID)
	}
	n, err := tx.CountWrongCode(ctx, u.ID)
	if err != nil || n < freeWrongCodes {
		return ErrBadCode, err
	}
	pause := codePauses[min(n-freeWrongCodes, len(codePauses)-1)]
	if err := tx.PauseCodes(ctx, u.ID, now.Add(pause)); err != nil {
		return nil, err
	}
	return ErrBadCode, w.Audit(ctx, u.Author, "user:"+u.Username, Ev("au.second_pause", u.Username, int(pause/time.Minute)))
}

// spendCode runs what follows a right code; a refused one is committed as it is and returned.
func spendCode(ctx context.Context, units UserUnits, key string, u *User, code string, now time.Time, then func(UserUnit) error) error {
	var refused error
	err := units.Write(ctx, func(w UserUnit) (err error) {
		if refused, err = useCode(ctx, w, key, u, code, now); err != nil || refused != nil {
			return err
		}
		return then(w)
	})
	if err != nil {
		return err
	}
	return refused
}

// TurnOffSecondStep removes it by a code. Every other session of the person ends.
func TurnOffSecondStep(ctx context.Context, units UserUnits, key string, u *User, keepSession, code string, now time.Time) error {
	return spendCode(ctx, units, key, u, code, now, func(w UserUnit) error {
		if _, err := w.SecondStepTx().DropSecondStep(ctx, u.ID); err != nil {
			return err
		}
		if err := w.SessionTx().DeleteOtherUserSessions(ctx, u.ID, keepSession); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "user:"+u.Username, Ev("au.second_off", u.Username))
	})
}

// RenewRecoveryCodes replaces all recovery codes by new ones. Every other session of the person ends.
func RenewRecoveryCodes(ctx context.Context, units UserUnits, key string, u *User, keepSession, code string, now time.Time) ([]string, error) {
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = spendCode(ctx, units, key, u, code, now, func(w UserUnit) error {
		if err := w.SecondStepTx().ReplaceRecoveryCodes(ctx, u.ID, hashes); err != nil {
			return err
		}
		if err := w.SessionTx().DeleteOtherUserSessions(ctx, u.ID, keepSession); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "user:"+u.Username, Ev("au.second_codes", u.Username))
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// ResetSecondStep removes it without a code: for a lost phone. The owner's is reset on the server only,
// and nobody resets their own this way.
func ResetSecondStep(ctx context.Context, units UserUnits, username string, onServer bool) error {
	name := NormUsername(username)
	return units.Write(ctx, func(w UserUnit) error {
		u, found, err := w.UserTx().UserByName(ctx, name)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.user", username)
		}
		if !onServer {
			if u.Kind == KindOwner {
				return i18n.Forbidden("err.second.owner_reset")
			}
			if p := PrincipalOf(ctx); p == nil || p.UserID == u.ID {
				return i18n.Forbidden("err.second.own_reset")
			}
		}
		had, err := w.SecondStepTx().DropSecondStep(ctx, u.ID)
		if err != nil {
			return err
		}
		if !had {
			return i18n.Conflict("err.second.not_on", u.Username)
		}
		if err := w.SessionTx().DeleteUserSessions(ctx, u.ID); err != nil {
			return err
		}
		who := AuditWho(ctx)
		if onServer {
			who = "server"
		}
		return w.Audit(ctx, who, "user:"+u.Username, Ev("au.second_reset", u.Username))
	})
}

// RequireSecondStep sets whether administrators must have it. Without the server key nobody could turn it on.
func RequireSecondStep(ctx context.Context, units UserUnits, key string, on bool) error {
	if on && key == "" {
		return i18n.Invalid("err.second.no_key")
	}
	return units.Write(ctx, func(w UserUnit) error {
		if err := w.SecondStepTx().SetAdminsNeedSecondStep(ctx, on); err != nil {
			return err
		}
		e := Ev("au.second_optional")
		if on {
			e = Ev("au.second_required")
		}
		return w.Audit(ctx, AuditWho(ctx), "board:second-step", e)
	})
}

// OpenPending remembers a right password until the code arrives. The row opens nothing by itself.
func OpenPending(ctx context.Context, units UserUnits, userID int64, issued time.Time) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := pendingPrefix + hex.EncodeToString(b)[1:]
	err := units.Write(ctx, func(w UserUnit) error {
		s := w.SessionTx()
		if err := s.DeleteExpired(ctx, issued); err != nil {
			return err
		}
		return s.InsertSession(ctx, Session{ID: id, UserID: userID, CreatedAt: issued, ExpiresAt: issued.Add(PendingTTL)})
	})
	return id, err
}

// PendingUser is whose code is awaited.
func PendingUser(ctx context.Context, sessions SessionRepo, users UserRepo, id string, now time.Time) (*User, bool) {
	if !strings.HasPrefix(id, pendingPrefix) {
		return nil, false
	}
	u, _, ok := liveUser(ctx, sessions, users, id, now)
	return u, ok
}

// PassSecondStep spends the code and the pending sign-in together and opens the session.
func PassSecondStep(ctx context.Context, units UserUnits, key, pending, code string, now, expires time.Time) (string, error) {
	if !strings.HasPrefix(pending, pendingPrefix) {
		return "", ErrNoPending
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	var refused error
	err := units.Write(ctx, func(w UserUnit) error {
		sessions := w.SessionTx()
		p, found, err := sessions.LiveSession(ctx, pending, now)
		if err != nil || !found {
			return orNoPending(err)
		}
		u, found, err := w.UserTx().UserByID(ctx, p.UserID)
		if err != nil || !found || u.Disabled {
			return orNoPending(err)
		}
		// take the account's turn, then look again: an attempt beside this one may have ended the pending sign-in
		if _, _, err := w.SecondStepTx().LockSecondStep(ctx, u.ID); err != nil {
			return err
		}
		if _, found, err = sessions.LiveSession(ctx, pending, now); err != nil || !found {
			return orNoPending(err)
		}
		if refused, err = useCode(ctx, w, key, u, code, now); err != nil {
			return err
		}
		if refused != nil {
			// a code refused unchecked is no wrong code
			if refused != ErrBadCode {
				return nil
			}
			n, err := sessions.CountWrongOnPending(ctx, pending)
			if err != nil || n < pendingWrongCodes {
				return err
			}
			if err := sessions.DeleteSession(ctx, pending); err != nil {
				return err
			}
			refused = ErrPendingSpent
			return w.Audit(ctx, u.Author, "user:"+u.Username, Ev("au.second_burned", u.Username))
		}
		ok, err := sessions.TakeSession(ctx, pending)
		if err != nil || !ok {
			return orNoPending(err)
		}
		return sessions.InsertSession(ctx, Session{ID: id, UserID: u.ID, CreatedAt: now, ExpiresAt: expires})
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

func orNoPending(err error) error {
	if err != nil {
		return err
	}
	return ErrNoPending
}

// eighty random bits each, so a plain hash of one cannot be searched back
func newRecoveryCodes() (codes, hashes []string, err error) {
	for range recoveryCodes {
		b := make([]byte, recoveryBytes)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, err
		}
		c := strings.ToLower(secretEncoding.EncodeToString(b))
		codes = append(codes, fmt.Sprintf("%s-%s-%s-%s", c[:4], c[4:8], c[8:12], c[12:]))
		hashes = append(hashes, recoveryHash(c))
	}
	return codes, hashes, nil
}

func recoveryHash(code string) string {
	sum := sha256.Sum256([]byte("doska-recovery-v1:" + code))
	return hex.EncodeToString(sum[:])
}

// KeyTrouble tells whether this server key can check the codes of those who have the second step.
func KeyTrouble(key string, steps []SecondStep) (missing, changed bool) {
	for _, s := range steps {
		if key == "" {
			return true, false
		}
		if _, err := openSecret(key, s); err != nil {
			return false, true
		}
	}
	return false, false
}
