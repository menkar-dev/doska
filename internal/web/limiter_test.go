package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

type limited struct {
	h   http.Handler
	lim *Limiter
}

func newLimited(t *testing.T, burst int, proxies string) limited {
	t.Helper()
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SetPassword(context.Background(), store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	trusted, err := ParseProxies(proxies)
	if err != nil {
		t.Fatal(err)
	}
	lim := NewLimiter(burst, time.Hour)
	lim.slow, lim.slowLogin = 0, 0
	h, err := newEnrollingHandler(st, nil, Config{Token: testToken, AllowedHosts: []string{"*"}, Limiter: lim, TrustedProxies: trusted})
	if err != nil {
		t.Fatal(err)
	}
	return limited{h, lim}
}

func (l limited) login(from, password string, forwarded ...string) int {
	r := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"username": {"owner"}, "password": {password}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return l.serve(r, from, forwarded)
}

func (l limited) bearer(from, token string, forwarded ...string) int {
	r := httptest.NewRequest("GET", "/api/v1/issues", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	return l.serve(r, from, forwarded)
}

func (l limited) serve(r *http.Request, from string, forwarded []string) int {
	r.RemoteAddr = from + ":1234"
	for _, f := range forwarded {
		r.Header.Add("X-Forwarded-For", f)
	}
	w := httptest.NewRecorder()
	l.h.ServeHTTP(w, r)
	return w.Code
}

func TestCorrectCredentialsPassEmptyBucket(t *testing.T) {
	l := newLimited(t, 3, "")
	for range 3 {
		l.login("10.0.0.1", "wrong-password")
	}
	if c := l.login("10.0.0.1", "wrong-password"); c != 429 {
		t.Errorf("неверный пароль: %d", c)
	}
	if c := l.bearer("10.0.0.1", "nope"); c != 429 {
		t.Errorf("неверный токен: %d", c)
	}
	if c := l.login("10.0.0.1", "owner-password-1"); c != 303 {
		t.Errorf("верный пароль: %d", c)
	}
	if c := l.bearer("10.0.0.1", testToken); c != 200 {
		t.Errorf("верный токен: %d", c)
	}
}

// Верные запросы не расходуют ведро.
func TestCorrectCredentialsCostNothing(t *testing.T) {
	l := newLimited(t, 2, "")
	for range 10 {
		if c := l.login("10.0.0.1", "owner-password-1"); c != 303 {
			t.Fatalf("вход: %d", c)
		}
		if c := l.bearer("10.0.0.1", testToken); c != 200 {
			t.Fatalf("токен: %d", c)
		}
	}
	if c := l.login("10.0.0.1", "wrong-password"); c != 401 {
		t.Errorf("первая неудача: %d", c)
	}
}

func TestOwnerLoginSurvivesForeignFailures(t *testing.T) {
	l := newLimited(t, 10, "")
	for i := range 10 * loginBurstFactor {
		l.login("10.0.1."+strconv.Itoa(i), "wrong-password")
	}
	if c := l.login("10.0.2.1", "owner-password-1"); c != 303 {
		t.Errorf("владелец после %d чужих неудач: %d", 10*loginBurstFactor, c)
	}
}

func TestParallelBearerGuessesStayLimited(t *testing.T) {
	l := newLimited(t, 5, "")
	var tried atomic.Int32
	var wg sync.WaitGroup
	for range 60 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.bearer("10.0.0.1", "nope") == 401 {
				tried.Add(1)
			}
		}()
	}
	wg.Wait()
	if tried.Load() != 5 {
		t.Errorf("прошло %d неверных токенов при burst 5", tried.Load())
	}
}

// При пустом ведре пароли проверяются по одному и не чаще раза в slow; очередь ограничена.
func TestSlowLane(t *testing.T) {
	l := NewLimiter(1, time.Hour)
	l.slow = 50 * time.Millisecond
	start := time.Now()
	var passed, refused atomic.Int32
	var wg sync.WaitGroup
	for range 3 * slowQueue {
		wg.Add(1)
		go func() {
			defer wg.Done()
			done, ok := l.Slow(context.Background(), "k", l.slow)
			if !ok {
				refused.Add(1)
				return
			}
			passed.Add(1)
			time.Sleep(time.Millisecond)
			done()
		}()
	}
	wg.Wait()
	if passed.Load() > slowQueue+1 || refused.Load() == 0 {
		t.Errorf("прошли %d, отказано %d", passed.Load(), refused.Load())
	}
	if took, want := time.Since(start), time.Duration(passed.Load()-1)*l.slow; took < want {
		t.Errorf("%d попыток за %v, ждали не меньше %v", passed.Load(), took, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := l.Slow(ctx, "k", l.slow); ok {
		t.Error("ушедший клиент занял очередь")
	}
}

func TestLimiterKeysAreBounded(t *testing.T) {
	l := NewLimiter(5, time.Hour)
	for i := range 3 * maxKeys {
		l.Acquire(strconv.Itoa(i))
		done, ok := l.Slow(canceled(), strconv.Itoa(i), 0)
		if ok {
			done()
		}
	}
	if len(l.keys) > maxKeys || len(l.gates) > maxKeys {
		t.Errorf("записей %d, очередей %d", len(l.keys), len(l.gates))
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestForwardedForOnlyFromTrustedProxy(t *testing.T) {
	l := newLimited(t, 2, "10.9.0.1, 10.8.0.0/16")
	// Доверенный прокси: у каждого клиента своё ведро.
	l.bearer("10.9.0.1", "nope", "203.0.113.1")
	l.bearer("10.9.0.1", "nope", "203.0.113.1")
	if c := l.bearer("10.9.0.1", "nope", "203.0.113.1"); c != 429 {
		t.Errorf("тот же клиент: %d", c)
	}
	if c := l.bearer("10.9.0.1", "nope", "203.0.113.2"); c != 401 {
		t.Errorf("другой клиент: %d", c)
	}
	// Дописанное клиентом слева не считается.
	if c := l.bearer("10.9.0.1", "nope", "198.51.100.7, 203.0.113.1"); c != 429 {
		t.Errorf("подставной левый адрес: %d", c)
	}
	// От недоверенного источника заголовок не читается.
	l.bearer("192.0.2.5", "nope", "203.0.113.10")
	l.bearer("192.0.2.5", "nope", "203.0.113.11")
	if c := l.bearer("192.0.2.5", "nope", "203.0.113.12"); c != 429 {
		t.Errorf("недоверенный источник: %d", c)
	}
}

// Вся сеть /64 — один ключ, IPv4 в записи IPv6 — тот же, что обычный.
func TestLimitKey(t *testing.T) {
	for ip, want := range map[string]string{"203.0.113.1": "203.0.113.1", "::ffff:203.0.113.1": "203.0.113.1",
		"2001:db8:1:2::1": "2001:db8:1:2::/64", "2001:db8:1:2:ffff:ffff:ffff:ffff": "2001:db8:1:2::/64",
		"2001:db8:1:3::1": "2001:db8:1:3::/64", "fe80::1%eth0": "fe80::/64", "nonsense": "nonsense"} {
		if got := limitKey(ip); got != want {
			t.Errorf("%s: %s, ждали %s", ip, got, want)
		}
	}
	l := newLimited(t, 2, "")
	l.bearer("[2001:db8::1]", "nope")
	l.bearer("[2001:db8::2]", "nope")
	if c := l.bearer("[2001:db8::3]", "nope"); c != 429 {
		t.Errorf("соседний адрес той же сети: %d", c)
	}
	if c := l.bearer("[2001:db8:0:1::1]", "nope"); c != 401 {
		t.Errorf("другая сеть: %d", c)
	}
}

func TestLoginLaneIsSlower(t *testing.T) {
	if l := NewLimiter(1, time.Hour); l.slow != 2*time.Second || l.slowLogin != 10*time.Second {
		t.Errorf("паузы: адрес %v, логин %v", l.slow, l.slowLogin)
	}
}

func TestUntrustedForwardedForIsLoggedOnce(t *testing.T) {
	logs := captureLog(t)
	l := newLimited(t, 20, "10.9.0.1")
	l.bearer("10.9.0.1", "nope", "203.0.113.1")
	if strings.Contains(logs.String(), "X-Forwarded-For") {
		t.Fatalf("от доверенного: %s", logs.String())
	}
	for range 3 {
		l.bearer("192.0.2.5", "nope", "203.0.113.1")
	}
	if n := strings.Count(logs.String(), "X-Forwarded-For от 192.0.2.5"); n != 1 {
		t.Errorf("строк %d: %s", n, logs.String())
	}
}

func TestClientIP(t *testing.T) {
	trusted, err := ParseProxies("127.0.0.1,10.0.0.0/8,::1")
	if err != nil {
		t.Fatal(err)
	}
	c := Config{TrustedProxies: trusted}
	for _, x := range []struct {
		peer string
		xff  []string
		want string
	}{
		{"192.0.2.1:5", []string{"203.0.113.1"}, "192.0.2.1"},
		{"127.0.0.1:5", nil, "127.0.0.1"},
		{"127.0.0.1:5", []string{"203.0.113.1, 10.0.0.2"}, "203.0.113.1"},
		{"127.0.0.1:5", []string{"198.51.100.1", "203.0.113.1"}, "203.0.113.1"},
		{"127.0.0.1:5", []string{"203.0.113.1:4444"}, "203.0.113.1"},
		{"127.0.0.1:5", []string{"203.0.113.1, garbage"}, "127.0.0.1"},
		{"127.0.0.1:5", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3"},
		{"[::1]:5", []string{"2001:db8::1"}, "2001:db8::1"},
		{"[::ffff:10.0.0.1]:5", []string{"203.0.113.1"}, "203.0.113.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = x.peer
		for _, v := range x.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := c.clientIP(r); got != x.want {
			t.Errorf("%s %v: %s, ждали %s", x.peer, x.xff, got, x.want)
		}
	}
	if _, err := ParseProxies("proxy.local"); err == nil {
		t.Error("имя хоста принято")
	}
}
