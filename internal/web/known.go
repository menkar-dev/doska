package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

// Known browser mark "k1.<id>.<expires>.<signature>", set after a password login, one per login name.
// It grants no rights, only its own attempt bucket (checkLogin).
const (
	knownVersion = "k1"
	knownTTL     = 90 * 24 * time.Hour
)

// Named like the login cookie (with __Host- too), plus a hash of the login name.
func (c Config) knownCookieName(r *http.Request, login string) (string, bool) {
	name, allowed := c.sessionCookieName(r)
	h := sha256.Sum256([]byte(login))
	return name + "_known_" + hex.EncodeToString(h[:8]), allowed
}

// The login is signed too, so another login's mark fails without a database lookup.
func (c Config) signKnown(login, payload string) string {
	return signSession(c.SessionKey, "known\n"+login+"\n"+payload)
}

// Id of this login's valid mark, "" for none.
func (c Config) knownMark(r *http.Request, login string) string {
	name, allowed := c.knownCookieName(r, login)
	ck, err := r.Cookie(name)
	if err != nil || !allowed || login == "" {
		return ""
	}
	i := strings.LastIndexByte(ck.Value, '.')
	if i < 0 {
		return ""
	}
	payload, sig := ck.Value[:i], ck.Value[i+1:]
	parts := strings.Split(payload, ".")
	if !equalSecret(sig, c.signKnown(login, payload)) || len(parts) != 3 || parts[0] != knownVersion {
		return ""
	}
	now := c.now()
	if exp, err := strconv.ParseInt(parts[2], 10, 64); err != nil || exp <= now.Unix() {
		return ""
	}
	u, ok := c.auth.KnownMarkUser(r.Context(), parts[1], now)
	if !ok || u.Username != login {
		return ""
	}
	return parts[1]
}

// Replaces the browser's former mark. A failure does not stop the login.
func (c Config) setKnownMark(w http.ResponseWriter, r *http.Request, u *service.UserDTO, replaced string) {
	name, allowed := c.knownCookieName(r, u.Username)
	if !allowed {
		return
	}
	now := c.now()
	exp := now.Add(knownTTL)
	id, err := c.auth.OpenKnownMark(r.Context(), u.ID, replaced, now, exp)
	if err != nil {
		log.Printf("вход: метка браузера не записана: %v", err)
		return
	}
	payload := fmt.Sprintf("%s.%s.%d", knownVersion, id, exp.Unix())
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: payload + "." + c.signKnown(u.Username, payload), Path: "/",
		Expires: exp, MaxAge: int(knownTTL / time.Second), HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: c.secure(r),
	})
}
