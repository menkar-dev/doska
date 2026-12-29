package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

const knownBurst = 3

type known struct {
	t   *testing.T
	st  *store.Store
	h   http.Handler
	lim *Limiter
	now time.Time
}

func newKnown(t *testing.T) *known {
	t.Helper()
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	store.Must(t, st.SetPassword(ctx, store.OwnerUser, "owner-password-1"))
	// sign-ins clean up by the real time, so the controlled clock starts there
	k := &known{t: t, st: st, now: time.Now().Truncate(time.Second)}
	k.lim = NewLimiter(knownBurst, time.Hour)
	k.lim.now = func() time.Time { return k.now }
	// a queued attempt waits until its request is cancelled
	k.lim.slow, k.lim.slowLogin = 0, time.Hour
	k.h, err = newEnrollingHandler(st, nil, Config{Token: testToken, AllowedHosts: []string{"*"}, Limiter: k.lim,
		SessionKey: []byte("known-test-key"), now: func() time.Time { return k.now }})
	store.Must(t, err)
	return k
}

func (k *known) post(ctx context.Context, from, user, password string, cookies ...*http.Cookie) *http.Response {
	r := httptest.NewRequestWithContext(ctx, "POST", "/login", strings.NewReader(url.Values{"username": {user}, "password": {password}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = from + ":1234"
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	k.h.ServeHTTP(w, r)
	return w.Result()
}

func (k *known) code(from, password string, cookies ...*http.Cookie) int {
	return k.post(context.Background(), from, "owner", password, cookies...).StatusCode
}

func markOf(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if strings.Contains(c.Name, "_known_") {
			return c
		}
	}
	return nil
}

func (k *known) signIn(from, user, password string, cookies ...*http.Cookie) *http.Cookie {
	k.t.Helper()
	resp := k.post(context.Background(), from, user, password, cookies...)
	m := markOf(resp)
	if resp.StatusCode != http.StatusSeeOther || m == nil {
		k.t.Fatalf("sign-in of %s: %d, mark %v", user, resp.StatusCode, m)
	}
	return m
}

func (k *known) busy(user string) {
	k.t.Helper()
	k.lim.mu.Lock()
	// its holder waits like the others, so the queue does not move
	k.lim.gates["login:"+user] = &gate{turn: make(chan struct{}, 1), last: k.now}
	k.lim.mu.Unlock()
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	k.t.Cleanup(func() { stop(); wg.Wait() })
	for i := range 20 {
		wg.Go(func() {
			k.post(ctx, fmt.Sprintf("10.1.0.%d", i), user, "wrong")
		})
	}
	login := func() int {
		k.lim.mu.Lock()
		defer k.lim.mu.Unlock()
		if g := k.lim.gates["login:"+user]; g != nil {
			return g.users
		}
		return 0
	}
	for deadline := time.Now().Add(10 * time.Second); login() < slowQueue; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			k.t.Fatal("the queue of the login never filled")
		}
	}
}

func TestKnownBrowserHasItsOwnBucket(t *testing.T) {
	k := newKnown(t)
	mark := k.signIn("10.0.0.1", "owner", "owner-password-1")
	k.busy("owner")
	for range 5 {
		mark = k.signIn("10.0.0.1", "owner", "owner-password-1", mark)
	}
}

func TestOnlyALiveMarkOfTheLoginCounts(t *testing.T) {
	k := newKnown(t)
	_, err := k.st.CreateUser(context.Background(), store.UserInput{Username: "mia", Password: "mia-password-1"})
	store.Must(t, err)
	old := k.signIn("10.0.0.1", "owner", "owner-password-1")
	mark := k.signIn("10.0.0.1", "owner", "owner-password-1", old)
	other := k.signIn("10.0.0.1", "mia", "mia-password-1")
	forged := *mark
	forged.Value = forged.Value[:len(forged.Value)-1] + map[bool]string{true: "0", false: "1"}[!strings.HasSuffix(forged.Value, "0")]
	renamed := *other
	renamed.Name = mark.Name
	k.busy("owner")
	for name, c := range map[string]*http.Cookie{"forged": &forged, "of another login": &renamed, "replaced": old} {
		if code := k.code("10.0.0.3", "owner-password-1", c); code != http.StatusTooManyRequests {
			t.Errorf("%s: %d", name, code)
		}
	}
	k.signIn("10.0.0.3", "owner", "owner-password-1", mark)
}

func TestMarkExpires(t *testing.T) {
	k := newKnown(t)
	mark := k.signIn("10.0.0.1", "owner", "owner-password-1")
	k.now = k.now.Add(knownTTL - time.Second)
	k.busy("owner")
	// the signed time and the stored one end together
	k.now = k.now.Add(time.Second)
	if code := k.code("10.0.0.1", "owner-password-1", mark); code != http.StatusTooManyRequests {
		t.Errorf("expired: %d", code)
	}
}

func TestAttemptsWithOneMarkAreLimited(t *testing.T) {
	k := newKnown(t)
	mark := k.signIn("10.0.0.1", "owner", "owner-password-1")
	k.busy("owner")
	var checked int
	for i := range 40 {
		if k.code(fmt.Sprintf("10.3.0.%d", i), "wrong", mark) == http.StatusUnauthorized {
			checked++
		}
	}
	if checked != knownBurst {
		t.Errorf("checked at once: %d", checked)
	}
	if code := k.code("10.3.1.1", "owner-password-1", mark); code != http.StatusTooManyRequests {
		t.Errorf("after the bucket of the mark is empty: %d", code)
	}
	// from one address the mark adds nothing to the address's own share
	k.now = k.now.Add(time.Duration(knownBurst) * time.Hour)
	checked = 0
	for range 40 {
		if k.code("10.4.0.1", "wrong", mark) == http.StatusUnauthorized {
			checked++
		}
	}
	if checked != knownBurst {
		t.Errorf("from one address: %d", checked)
	}
}

func TestMarkEndsWithAllSessions(t *testing.T) {
	k := newKnown(t)
	mark := k.signIn("10.0.0.1", "owner", "owner-password-1")
	store.Must(t, k.st.SetPassword(context.Background(), store.OwnerUser, "owner-password-2"))
	k.busy("owner")
	if code := k.code("10.0.0.1", "owner-password-2", mark); code != http.StatusTooManyRequests {
		t.Errorf("after the password change: %d", code)
	}
}

func TestMarkEndsWhenTheUserIsDisabled(t *testing.T) {
	k := newKnown(t)
	ctx := context.Background()
	u, err := k.st.CreateUser(ctx, store.UserInput{Username: "mia", Password: "mia-password-1"})
	store.Must(t, err)
	mark := k.signIn("10.0.0.1", "mia", "mia-password-1")
	for _, off := range []bool{true, false} {
		_, err = k.st.UpdateUser(ctx, u.ID, store.UserPatch{Disabled: &off})
		store.Must(t, err)
	}
	k.busy("mia")
	if code := k.post(ctx, "10.0.0.1", "mia", "mia-password-1", mark).StatusCode; code != http.StatusTooManyRequests {
		t.Errorf("after the user was disabled and enabled again: %d", code)
	}
}

func TestMarkIsNotASignIn(t *testing.T) {
	k := newKnown(t)
	resp := k.post(context.Background(), "10.0.0.1", "owner", "owner-password-1")
	mark := markOf(resp)
	if mark == nil || !mark.HttpOnly || mark.SameSite != http.SameSiteLaxMode || mark.MaxAge != int(knownTTL/time.Second) || mark.Path != "/" {
		t.Fatalf("mark: %+v", mark)
	}
	id := strings.Split(mark.Value, ".")[1]
	// neither the mark itself nor a session cookie made of its number opens anything
	for _, v := range []string{mark.Value, sessionCookie([]byte("known-test-key"), id, time.Now(), time.Now().Add(time.Hour))} {
		r := httptest.NewRequest("GET", "/api/v1/issues", nil)
		r.AddCookie(&http.Cookie{Name: authCookie, Value: v})
		r.AddCookie(mark)
		w := httptest.NewRecorder()
		k.h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", v, w.Code)
		}
	}
}

func TestMarkOverTLS(t *testing.T) {
	srv, _ := behindTLS(t, Config{HTTPSOnly: true, Limiter: NewLimiter(3, time.Hour)})
	resp := postLogin(t, srv, hostHdr("board.example"), header("X-Forwarded-Proto", "https"))
	m := markOf(resp)
	if m == nil || !strings.HasPrefix(m.Name, "__Host-") || !m.Secure || !m.HttpOnly {
		t.Fatalf("mark: %+v", m)
	}
}

func TestFailedSignInLeavesNoMark(t *testing.T) {
	k := newKnown(t)
	if resp := k.post(context.Background(), "10.0.0.1", "owner", "wrong"); markOf(resp) != nil {
		t.Errorf("mark after a wrong password")
	}
}
