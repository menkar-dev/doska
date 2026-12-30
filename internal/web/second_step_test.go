package web

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

const testSecretKey = "invented-server-key-0123456789abcdef"

type secondEnv struct {
	srv *httptest.Server
	st  *store.Store
	svc *service.Service
	// how far the board's clock runs ahead, so that a next code can be had without waiting
	ahead atomic.Int64
}

func (e *secondEnv) now() time.Time { return time.Now().Add(time.Duration(e.ahead.Load())) }

func newSecondEnv(t *testing.T, key string, mod ...func(*Config)) *secondEnv {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	e := &secondEnv{st: st}
	st.Now = e.now
	e.svc = service.New(st)
	e.svc.SecondStep().UseSecretKey(key)
	e.svc.SecondStep().Allow(true)
	cfg := Config{AllowedHosts: []string{"*"}, Token: usersToken, SessionKey: []byte(testSecretKey)}
	for _, m := range mod {
		m(&cfg)
	}
	h, err := newEnrollingHandlerWith(st, e.svc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(h)
	t.Cleanup(func() { e.srv.Close(); st.Close() })
	return e
}

type answer struct {
	code    int
	body    string
	header  http.Header
	cookies []*http.Cookie
}

func (p answer) cookie(name string) *http.Cookie {
	for _, c := range p.cookies {
		if c.Name == name && c.Value != "" {
			return c
		}
	}
	return nil
}

// a browser's request without following redirects; form nil is a GET
func (e *secondEnv) browse(t *testing.T, path string, form url.Values, cookies ...*http.Cookie) answer {
	t.Helper()
	method, body := "GET", io.Reader(nil)
	if form != nil {
		method, body = "POST", strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, string(b), resp.Header, resp.Cookies()}
}

func (e *secondEnv) password(t *testing.T, user, pw string) answer {
	t.Helper()
	return e.browse(t, "/login", url.Values{"username": {user}, "password": {pw}})
}

const stepCookie = authCookie + "_step"

// the password step of an account that has the second one
func (e *secondEnv) pending(t *testing.T, user, pw string) *http.Cookie {
	t.Helper()
	p := e.password(t, user, pw)
	if p.code != 303 || !strings.HasPrefix(p.header.Get("Location"), "/login/code") || p.cookie(authCookie) != nil || p.cookie(stepCookie) == nil {
		t.Fatalf("password of %s: %d %s %v", user, p.code, p.header.Get("Location"), p.cookies)
	}
	return p.cookie(stepCookie)
}

func (e *secondEnv) code(t *testing.T, step *http.Cookie, code string) answer {
	t.Helper()
	return e.browse(t, "/login/code", url.Values{"code": {code}}, step)
}

var (
	secretRE = regexp.MustCompile(`<code class="secret">([A-Z2-7]+)</code>`)
	codeRE   = regexp.MustCompile(`<li><code>([a-z2-7-]+)</code></li>`)
)

type device struct {
	e      *secondEnv
	secret []byte
}

// a code no step has used yet: the clock moves one step on first
func (d *device) next() string {
	d.e.ahead.Add(int64(30 * time.Second))
	return d.now()
}

func (d *device) now() string { return service.TOTPCode(d.secret, d.e.now()) }

func (d *device) wrong() string {
	for n := 0; ; n++ {
		c := fmt.Sprintf("%06d", n)
		ok := true
		for _, shift := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
			ok = ok && c != service.TOTPCode(d.secret, d.e.now().Add(shift))
		}
		if ok {
			return c
		}
	}
}

func codesOf(body string) (out []string) {
	for _, m := range codeRE.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func (e *secondEnv) start(t *testing.T, c *http.Cookie, pw string) *device {
	t.Helper()
	p := e.browse(t, "/account/second-step/start", url.Values{"password": {pw}}, c)
	m := secretRE.FindStringSubmatch(p.body)
	if p.code != 200 || m == nil || !strings.Contains(p.body, `<svg class="qr"`) {
		t.Fatalf("start: %d %s", p.code, p.body)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return &device{e, secret}
}

// turns the second step on for a signed-in browser and returns the recovery codes
func (e *secondEnv) enroll(t *testing.T, c *http.Cookie, pw string) (*device, []string) {
	t.Helper()
	d := e.start(t, c, pw)
	p := e.browse(t, "/account/second-step/confirm", url.Values{"code": {d.next()}}, c)
	codes := codesOf(p.body)
	if p.code != 200 || len(codes) != 10 {
		t.Fatalf("confirm: %d %s", p.code, p.body)
	}
	return d, codes
}

func (e *secondEnv) signIn(t *testing.T, user, pw string) *http.Cookie {
	t.Helper()
	c := e.password(t, user, pw).cookie(authCookie)
	if c == nil {
		t.Fatalf("no session for %s", user)
	}
	return c
}

func (e *secondEnv) account(t *testing.T, name, role string) int64 {
	t.Helper()
	owner := &sess{e.srv, e.signIn(t, store.OwnerUser, "owner-password-1")}
	var u service.UserDTO
	jsonInto(t, owner.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "password": name + "-password-1", "role": role}, 201), &u)
	return u.ID
}

func (e *secondEnv) opens(t *testing.T, c *http.Cookie) bool {
	t.Helper()
	return e.browse(t, "/api/v1/projects", nil, c).code == 200
}

func (e *secondEnv) audited(t *testing.T, key string) (n int) {
	t.Helper()
	if err := e.st.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE key = ?`, key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSecondStepTurnsOnOnlyByARightCode(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	old := e.signIn(t, "anna", "anna-password-1")
	mine := e.signIn(t, "anna", "anna-password-1")

	d := e.start(t, mine, "anna-password-1")
	p := e.browse(t, "/account/second-step/confirm", url.Values{"code": {d.wrong()}}, mine)
	if p.code != 400 || secretRE.MatchString(p.body) || len(codesOf(p.body)) != 0 || !strings.Contains(p.body, "/account/second-step/confirm") {
		t.Fatalf("a wrong code: %d %s", p.code, p.body)
	}
	e.signIn(t, "anna", "anna-password-1")

	if p = e.browse(t, "/account/second-step/confirm", url.Values{"code": {d.next()}}, mine); p.code != 200 {
		t.Fatalf("confirm: %d %s", p.code, p.body)
	}
	if e.opens(t, old) || !e.opens(t, mine) {
		t.Fatal("turning it on keeps this session and ends the others")
	}
	step := e.pending(t, "anna", "anna-password-1")
	for _, c := range []*http.Cookie{step, {Name: authCookie, Value: step.Value}} {
		if got := e.browse(t, "/api/v1/projects", nil, c); got.code != 401 {
			t.Fatalf("api after the password only: %d", got.code)
		}
		if got := e.browse(t, "/", nil, c); got.code != 303 || !strings.HasPrefix(got.header.Get("Location"), "/login") {
			t.Fatalf("page after the password only: %d", got.code)
		}
	}
	// the pending row read as a session is none
	id := strings.Split(step.Value, ".")[1]
	now := time.Now()
	forged := &http.Cookie{Name: authCookie, Value: sessionCookie([]byte(testSecretKey), id, now, now.Add(time.Hour))}
	if e.opens(t, forged) {
		t.Fatal("a pending sign-in works as a session")
	}
	in := e.code(t, step, d.next())
	if in.code != 303 || !e.opens(t, in.cookie(authCookie)) {
		t.Fatalf("code: %d %s", in.code, in.body)
	}
	if p := e.code(t, step, d.next()); p.code != 303 || p.header.Get("Location") != "/login" {
		t.Fatalf("a spent pending sign-in: %d", p.code)
	}
}

func TestCodeWorksOnce(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	d, _ := e.enroll(t, e.signIn(t, "anna", "anna-password-1"), "anna-password-1")

	first, second := e.pending(t, "anna", "anna-password-1"), e.pending(t, "anna", "anna-password-1")
	code := d.next()
	if p := e.code(t, first, code); p.code != 303 {
		t.Fatalf("first use: %d %s", p.code, p.body)
	}
	used, wrong := e.code(t, second, code), e.code(t, second, d.wrong())
	if used.code != 401 || used.cookie(authCookie) != nil || used.code != wrong.code || used.body != wrong.body {
		t.Fatalf("a used code and a wrong one answer alike: %d %d", used.code, wrong.code)
	}

	// one code from several browsers at once opens one session
	steps := make([]*http.Cookie, 6)
	for i := range steps {
		steps[i] = e.pending(t, "anna", "anna-password-1")
	}
	code = d.next()
	var wg sync.WaitGroup
	var in atomic.Int32
	for _, s := range steps {
		wg.Go(func() {
			if e.code(t, s, code).cookie(authCookie) != nil {
				in.Add(1)
			}
		})
	}
	wg.Wait()
	if in.Load() != 1 {
		t.Fatalf("sessions from one code: %d", in.Load())
	}
}

func TestWrongPasswordSaysTheSameWithAndWithoutSecondStep(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	e.account(t, "boris", "member")
	e.enroll(t, e.signIn(t, "anna", "anna-password-1"), "anna-password-1")
	a, b := e.password(t, "anna", "not-her-password"), e.password(t, "boris", "not-his-password")
	if a.code != 401 || a.code != b.code || a.body != b.body || a.cookie(stepCookie) != nil {
		t.Fatalf("answers differ: %d %d", a.code, b.code)
	}
}

func TestWrongCodesShareTheLimitOfWrongPasswords(t *testing.T) {
	l := NewLimiter(3, time.Hour)
	l.slow, l.slowLogin = 0, 0
	e := newSecondEnv(t, testSecretKey, func(c *Config) { c.Limiter = l })
	e.account(t, "anna", "member")
	d, _ := e.enroll(t, e.signIn(t, "anna", "anna-password-1"), "anna-password-1")
	step := e.pending(t, "anna", "anna-password-1")
	for range 2 {
		if p := e.password(t, "anna", "guess"); p.code != 401 {
			t.Fatalf("wrong password: %d", p.code)
		}
	}
	if p := e.code(t, step, d.wrong()); p.code != 401 {
		t.Fatalf("the last token: %d", p.code)
	}
	if p := e.code(t, step, d.wrong()); p.code != 429 {
		t.Fatalf("over the limit: %d", p.code)
	}
}

func TestRecoveryCodesWorkOnceAndAreKeptAsHashes(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	c := e.signIn(t, "anna", "anna-password-1")
	_, codes := e.enroll(t, c, "anna-password-1")

	var stored string
	if err := e.st.DB.QueryRow(`SELECT string_agg(hash, ' ') FROM recovery_codes`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, code := range codes {
		if strings.Contains(stored, code) || strings.Contains(stored, strings.ReplaceAll(code, "-", "")) {
			t.Fatal("a recovery code is stored in the clear")
		}
	}
	if p := e.browse(t, "/account/second-step", nil, c); len(codesOf(p.body)) != 0 || secretRE.MatchString(p.body) {
		t.Fatal("the codes or the secret are shown again")
	}
	if p := e.code(t, e.pending(t, "anna", "anna-password-1"), strings.ToUpper(codes[0])); p.code != 303 {
		t.Fatalf("a recovery code: %d %s", p.code, p.body)
	}
	if p := e.code(t, e.pending(t, "anna", "anna-password-1"), codes[0]); p.code != 401 {
		t.Fatalf("the same one again: %d", p.code)
	}
	if p := e.code(t, e.pending(t, "anna", "anna-password-1"), codes[1]); p.code != 303 {
		t.Fatalf("another one: %d", p.code)
	}
	if e.audited(t, "au.second_recovery_used") != 2 {
		t.Fatal("use of recovery codes is not in the audit")
	}
}

func TestSecretIsSealedWithTheServerKey(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	d, codes := e.enroll(t, e.signIn(t, "anna", "anna-password-1"), "anna-password-1")
	var stored string
	if err := e.st.DB.QueryRow(`SELECT secret FROM second_steps`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	text := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(d.secret)
	if strings.Contains(stored, text) || strings.Contains(stored, string(d.secret)) {
		t.Fatal("the secret is stored in the clear")
	}
	// the same database under another key: the app's codes cannot be checked, recovery codes still work
	e.svc.SecondStep().UseSecretKey("another-server-key-0123456789abcdef")
	owner := e.signIn(t, store.OwnerUser, "owner-password-1")
	// whoever has only the password is told nothing of the server; an administrator is told in the settings
	for key, told := range map[string]string{"another-server-key-0123456789abcdef": "not the one the second step was set up with",
		"": "the server has no TASKBOARD_SECRET_KEY"} {
		e.svc.SecondStep().UseSecretKey(key)
		e.svc.SecondStep().Allow(true)
		p := e.code(t, e.pending(t, "anna", "anna-password-1"), d.next())
		if p.code != 401 || !strings.Contains(p.body, "The code was not accepted.") || strings.Contains(p.body, "TASKBOARD") || strings.Contains(p.body, "server key") {
			t.Fatalf("code page under key %q: %d %s", key, p.code, p.body)
		}
		if got := e.browse(t, "/settings/users", nil, owner); !strings.Contains(got.body, told) {
			t.Fatalf("settings under key %q do not say what is wrong", key)
		}
	}
	p := answer{}
	if p = e.code(t, e.pending(t, "anna", "anna-password-1"), codes[0]); p.code != 303 {
		t.Fatalf("a recovery code under another key: %d", p.code)
	}

	bare := newSecondEnv(t, "")
	c := bare.signIn(t, store.OwnerUser, "owner-password-1")
	p = bare.browse(t, "/account/second-step/start", url.Values{"password": {"owner-password-1"}}, c)
	if p.code != 400 || !strings.Contains(p.body, "TASKBOARD_SECRET_KEY") || secretRE.MatchString(p.body) {
		t.Fatalf("without a key: %d %s", p.code, p.body)
	}
}

func TestTurningOffAndNewCodesAskPasswordAndCode(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	mine := e.signIn(t, "anna", "anna-password-1")
	d, codes := e.enroll(t, mine, "anna-password-1")
	other := func() *http.Cookie {
		t.Helper()
		c := e.code(t, e.pending(t, "anna", "anna-password-1"), d.next()).cookie(authCookie)
		if !e.opens(t, c) {
			t.Fatal("no second session")
		}
		return c
	}
	for _, path := range []string{"/account/second-step/codes", "/account/second-step/off"} {
		keep := other()
		for _, form := range []url.Values{
			{"password": {"not-her-password"}, "code": {d.next()}},
			{"password": {"anna-password-1"}, "code": {d.wrong()}},
			{"password": {"anna-password-1"}},
			{"code": {d.next()}},
		} {
			if p := e.browse(t, path, form, mine); p.code != 400 || len(codesOf(p.body)) != 0 {
				t.Fatalf("%s %v: %d", path, form, p.code)
			}
		}
		e.pending(t, "anna", "anna-password-1") // still on
		if !e.opens(t, keep) {
			t.Fatal("a refusal ended sessions")
		}
		p := e.browse(t, path, url.Values{"password": {"anna-password-1"}, "code": {d.next()}}, mine)
		if strings.HasSuffix(path, "codes") {
			fresh := codesOf(p.body)
			if p.code != 200 || len(fresh) != 10 {
				t.Fatalf("new codes: %d %s", p.code, p.body)
			}
			if got := e.code(t, e.pending(t, "anna", "anna-password-1"), codes[0]); got.code != 401 {
				t.Fatalf("an old recovery code: %d", got.code)
			}
		} else if p.code != 303 {
			t.Fatalf("off: %d %s", p.code, p.body)
		}
		if e.opens(t, keep) || !e.opens(t, mine) {
			t.Fatalf("%s: the other sessions end, this one stays", path)
		}
	}
	e.signIn(t, "anna", "anna-password-1")
}

func TestSecondStepReset(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	anna := e.account(t, "anna", "member")
	boris := e.account(t, "boris", "admin")
	annas := e.signIn(t, "anna", "anna-password-1")
	e.enroll(t, annas, "anna-password-1")
	ownerC := e.signIn(t, store.OwnerUser, "owner-password-1")
	b := e.signIn(t, "boris", "boris-password-1")
	admin := &sess{e.srv, b}
	e.enroll(t, ownerC, "owner-password-1")
	e.enroll(t, b, "boris-password-1")
	var ownerID int64
	if err := e.st.DB.QueryRow(`SELECT id FROM users WHERE kind = 'owner'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	path := func(id int64) string { return fmt.Sprintf("/api/v1/users/%d/second-step", id) }

	if p := e.browse(t, "/settings/users", nil, b); !strings.Contains(p.body, `data-act="reset-second"`) {
		t.Fatal("no reset button")
	}
	// not by a token, an administrator's own included
	var mine struct{ Token string }
	jsonInto(t, admin.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/tokens", boris), map[string]any{"name": "ci"}, 201), &mine)
	if code, out := withToken(t, e.srv, mine.Token, "DELETE", path(anna), nil); code != 403 {
		t.Fatalf("a personal token resets: %d %s", code, out)
	}
	admin.want(t, "DELETE", path(boris), nil, 403)
	admin.want(t, "DELETE", path(ownerID), nil, 403)
	if code, _ := asAgent(t, e.srv, "DELETE", path(anna), nil); code != 403 {
		t.Fatalf("a token resets: %d", code)
	}
	admin.want(t, "DELETE", path(anna), nil, 200)
	if e.opens(t, annas) || e.audited(t, "au.second_reset") != 1 {
		t.Fatal("the reset ends the sessions and is audited")
	}
	e.signIn(t, "anna", "anna-password-1")
	admin.want(t, "DELETE", path(anna), nil, 409)

	if err := e.svc.SecondStep().ResetOnServer(context.Background(), store.OwnerUser); err != nil {
		t.Fatal(err)
	}
	if e.opens(t, ownerC) || e.audited(t, "au.second_reset") != 2 {
		t.Fatal("the command ends the sessions and is audited")
	}
	e.signIn(t, store.OwnerUser, "owner-password-1")
}

func TestRequiredForAdministrators(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "boris", "admin")
	e.account(t, "anna", "member")
	owner := e.signIn(t, store.OwnerUser, "owner-password-1")
	boris := e.signIn(t, "boris", "boris-password-1")
	anna := e.signIn(t, "anna", "anna-password-1")

	require := url.Values{"required": {"true"}}
	if p := e.browse(t, "/settings/users/second-step", require, anna); p.code != 403 {
		t.Fatalf("a member requires it: %d", p.code)
	}
	if p := e.browse(t, "/settings/users/second-step", require, owner); p.code != 303 {
		t.Fatalf("require: %d %s", p.code, p.body)
	}
	if !e.opens(t, anna) {
		t.Fatal("a member is held")
	}
	for _, path := range []string{"/", "/account", "/settings/users", "/search", "/account/second-step/", "/login/code/.."} {
		p := e.browse(t, path, nil, boris)
		if p.code == 200 {
			t.Fatalf("%s is open without the second step", path)
		}
		if path == "/" && p.header.Get("Location") != "/account/second-step" {
			t.Fatalf("%s leads to %q", path, p.header.Get("Location"))
		}
	}
	for _, path := range []string{"/api/v1/projects", "/api/projects", "/api/v1/events", "/api/v1/users"} {
		if p := e.browse(t, path, nil, boris); p.code != 403 || !strings.Contains(p.body, "err.second.required") {
			t.Fatalf("%s: %d %s", path, p.code, p.body)
		}
	}
	if p := e.browse(t, "/settings/users/second-step", url.Values{"required": {"false"}}, boris); p.header.Get("Location") != "/account/second-step" {
		t.Fatalf("lifting the requirement without the second step: %d", p.code)
	}
	for _, path := range []string{"/account/second-step", "/static/style.css"} {
		if p := e.browse(t, path, nil, boris); p.code != 200 {
			t.Fatalf("%s: %d", path, p.code)
		}
	}
	e.enroll(t, boris, "boris-password-1")
	if !e.opens(t, boris) {
		t.Fatal("still held after turning it on")
	}
	if e.audited(t, "au.second_required") != 1 {
		t.Fatal("the requirement is not audited")
	}

	bare := newSecondEnv(t, "")
	o := bare.signIn(t, store.OwnerUser, "owner-password-1")
	if p := bare.browse(t, "/settings/users/second-step", require, o); p.code == 303 || !bare.opens(t, o) {
		t.Fatalf("required without a key: %d", p.code)
	}
}

// Two processes on one database: the other one learns of the requirement without a restart.
func TestRequirementReachesAnotherProcess(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	boris := &service.UserDTO{ID: e.account(t, "boris", "admin"), Kind: "human", Role: "admin", HasPassword: true}
	owner := e.signIn(t, store.OwnerUser, "owner-password-1")
	other := service.New(e.st).SecondStep()
	other.Allow(true)
	held := func() bool {
		must, err := other.MustEnroll(context.Background(), boris)
		if err != nil {
			t.Fatal(err)
		}
		return must
	}
	if held() {
		t.Fatal("held before the requirement")
	}
	if p := e.browse(t, "/settings/users/second-step", url.Values{"required": {"true"}}, owner); p.code != 303 {
		t.Fatalf("require: %d %s", p.code, p.body)
	}
	e.ahead.Add(int64(time.Minute))
	if !held() {
		t.Fatal("the other process does not know of the requirement")
	}
}

func TestTokensPassTheSecondStep(t *testing.T) {
	e := newRunsEnv(t, 5, func(c *Config) { c.IssueSecret = testIssueSecret })
	e.svc.SecondStep().UseSecretKey(testSecretKey)
	e.svc.SecondStep().Allow(true)
	var owner, bot int64
	if err := e.st.DB.QueryRow(`SELECT id FROM users WHERE kind = 'owner'`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DB.QueryRow(`SELECT id FROM users WHERE author = 'bot-dev-1'`).Scan(&bot); err != nil {
		t.Fatal(err)
	}
	var u service.UserDTO
	jsonInto(t, e.admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "boris", "password": "boris-password-1", "role": "admin"}, 201), &u)
	boris := mustLogin(t, e.srv, "boris", "boris-password-1")
	mine, agents := issueToken(t, boris, u.ID), issueToken(t, e.admin, bot)

	// the second step on for one administrator, required and missing for the other
	err := e.st.UserUnits().Write(context.Background(), func(w issue.UserUnit) error {
		tx := w.SecondStepTx()
		if _, err := tx.PutPendingSecret(context.Background(), owner, "sealed"); err != nil {
			return err
		}
		_, err := tx.EnableSecondStep(context.Background(), owner, "sealed", 1)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	require, _ := http.NewRequest("POST", e.srv.URL+"/settings/users/second-step", strings.NewReader("required=true"))
	require.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	require.AddCookie(e.admin.cookie)
	if resp, err := http.DefaultTransport.RoundTrip(require); err != nil || resp.StatusCode != 303 {
		t.Fatalf("require: %v %v", err, resp)
	}
	if code, _ := boris.do(t, "GET", "/api/v1/projects", nil); code != 403 {
		t.Fatalf("the browser session of boris: %d", code)
	}
	for name, token := range map[string]string{"shared": usersToken, "personal": mine.Token, "agent": agents.Token} {
		if code, out := withToken(t, e.srv, token, "GET", "/api/v1/projects", nil); code != 200 {
			t.Errorf("%s token: %d %s", name, code, out)
		}
	}
	for name, token := range map[string]string{"shared": usersToken, "agent": agents.Token} {
		call := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}
		if code, out := mcpRaw(t, e.srv, token, nil, call); code != 200 {
			t.Errorf("mcp by %s token: %d %s", name, code, out)
		}
	}
	if code, _, out := e.call(t, e.token, "GET", "/api/v1/runner/runs", nil); code != 200 {
		t.Errorf("doska-runner: %d %s", code, out)
	}
}

func jsonInto(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}

func TestSecondStepPagesInRussianAndTheGuideForALostPhone(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	c := e.signIn(t, store.OwnerUser, "owner-password-1")
	ru := &http.Cookie{Name: langCookie, Value: "ru"}
	if p := e.browse(t, "/account/second-step", nil, c, ru); !strings.Contains(p.body, "Второй шаг входа") || !strings.Contains(p.body, "Настроить") {
		t.Fatalf("russian page: %s", p.body)
	}
	e.enroll(t, c, "owner-password-1")
	step := e.pending(t, store.OwnerUser, "owner-password-1")
	if p := e.browse(t, "/login/code", nil, step, ru); !strings.Contains(p.body, "Код из приложения") || !strings.Contains(p.body, "кодов восстановления") {
		t.Fatalf("russian code page: %s", p.body)
	}
	for file, heading := range map[string]string{"../../docs/setup.md": "**A lost phone**", "../../docs/setup.ru.md": "**Потерян телефон**"} {
		b, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(b), heading) || !strings.Contains(string(b), "-reset-second-step") {
			t.Errorf("%s does not say what to do when the phone is lost: %v", file, err)
		}
	}
}

// gives a wrong code to a fresh pending sign-in
func (e *secondEnv) miss(t *testing.T, d *device) answer {
	t.Helper()
	return e.code(t, e.pending(t, "anna", "anna-password-1"), d.wrong())
}

// what a right code gets now: a session, or the pause it has to wait out
func (e *secondEnv) try(t *testing.T, d *device) (answer, bool) {
	t.Helper()
	p := e.code(t, e.pending(t, "anna", "anna-password-1"), d.now())
	return p, p.cookie(authCookie) != nil
}

func TestWrongCodesArePausedPerAccount(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	mine := e.signIn(t, "anna", "anna-password-1")
	d, codes := e.enroll(t, mine, "anna-password-1")
	paused := func(p answer, minutes int) bool {
		return p.code == 429 && p.cookie(authCookie) == nil && strings.Contains(p.body, fmt.Sprintf("Try again in %d min", minutes))
	}
	// past the pause, and on to a code not used yet
	wait := func(d0 time.Duration) { e.ahead.Add(int64(d0 + 30*time.Second)) }

	step := e.pending(t, "anna", "anna-password-1")
	for n := range 4 {
		if p := e.code(t, step, d.wrong()); p.code != 401 || !strings.Contains(p.body, "not accepted") {
			t.Fatalf("wrong code %d: %d", n+1, p.code)
		}
	}
	fifth := d.wrong()
	p := e.code(t, step, fifth)
	if p.code != 401 || !strings.Contains(p.body, "Enter your password again") || !strings.Contains(p.body, `name="password"`) {
		t.Fatalf("the fifth wrong code ends the pending sign-in: %d %s", p.code, p.body)
	}
	if got := e.code(t, step, d.next()); got.header.Get("Location") != "/login" || got.cookie(authCookie) != nil {
		t.Fatalf("an ended pending sign-in: %d", got.code)
	}
	if e.audited(t, "au.second_burned") != 1 || e.audited(t, "au.second_pause") != 1 {
		t.Fatal("the ended sign-in and the pause are in the audit")
	}
	var written string
	if err := e.st.DB.QueryRow(`SELECT string_agg(text || coalesce(args, ''), ' ') FROM audit WHERE key IN ('au.second_burned', 'au.second_pause')`).Scan(&written); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(written, fifth) {
		t.Fatal("the code is in the audit")
	}

	// a right code is not looked at during the pause, and asking does not end the sign-in or lengthen the pause
	step = e.pending(t, "anna", "anna-password-1")
	for range 7 {
		if p := e.code(t, step, d.now()); !paused(p, 1) {
			t.Fatalf("during the pause: %d %s", p.code, p.body)
		}
	}
	// kept in the database, so a restart does not end it
	restarted := service.New(e.st)
	restarted.SecondStep().UseSecretKey(testSecretKey)
	restarted.SecondStep().Allow(true)
	h, err := newEnrollingHandlerWith(e.st, restarted, Config{AllowedHosts: []string{"*"}, SessionKey: []byte(testSecretKey)})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	other := &secondEnv{srv: srv, st: e.st, svc: restarted}
	if p := other.code(t, step, d.now()); !paused(p, 1) {
		t.Fatalf("after a restart: %d", p.code)
	}
	// nor do the forms of a signed-in person get around it
	got := e.browse(t, "/account/second-step/off", url.Values{"password": {"anna-password-1"}, "code": {d.now()}}, mine)
	if got.code == 303 || !strings.Contains(got.body, "Try again in") {
		t.Fatalf("turning off during the pause: %d", got.code)
	}

	for _, v := range []struct {
		before time.Duration
		pause  int
	}{{time.Minute, 5}, {5 * time.Minute, 15}, {15 * time.Minute, 60}, {time.Hour, 60}} {
		wait(v.before)
		if p := e.miss(t, d); p.code != 401 {
			t.Fatalf("after %v: %d", v.before, p.code)
		}
		if p, in := e.try(t, d); in || !paused(p, v.pause) {
			t.Fatalf("after %v want a pause of %d min: %d %s", v.before, v.pause, p.code, p.body)
		}
	}

	// a right code ends the count
	wait(time.Hour)
	if p, in := e.try(t, d); !in {
		t.Fatalf("after the pause: %d %s", p.code, p.body)
	}
	for range 4 {
		e.miss(t, d)
	}
	d.next()
	if p, in := e.try(t, d); !in {
		t.Fatalf("four in a row pause nothing: %d %s", p.code, p.body)
	}

	// recovery codes are not paused, and one of them ends the pause too
	for range 5 {
		e.miss(t, d)
	}
	if p, in := e.try(t, d); in || !paused(p, 1) {
		t.Fatalf("not paused: %d", p.code)
	}
	if p := e.code(t, e.pending(t, "anna", "anna-password-1"), codes[0]); p.cookie(authCookie) == nil {
		t.Fatalf("a recovery code during the pause: %d %s", p.code, p.body)
	}
	d.next()
	if p, in := e.try(t, d); !in {
		t.Fatalf("after a recovery code: %d %s", p.code, p.body)
	}
}

func TestCodesGivenAtOnceAreCountedOneByOne(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	d, _ := e.enroll(t, e.signIn(t, "anna", "anna-password-1"), "anna-password-1")
	steps := make([]*http.Cookie, 12)
	for i := range steps {
		steps[i] = e.pending(t, "anna", "anna-password-1")
	}
	wrong := d.wrong()
	var wg sync.WaitGroup
	for _, s := range steps {
		wg.Go(func() { e.code(t, s, wrong) })
	}
	wg.Wait()
	var checked int
	if err := e.st.DB.QueryRow(`SELECT wrong_codes FROM second_steps`).Scan(&checked); err != nil {
		t.Fatal(err)
	}
	if checked != 5 {
		t.Fatalf("codes looked at before the pause: %d", checked)
	}
}

func TestPendingSignInEndsWithTheAccountsSessions(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	anna := e.account(t, "anna", "member")
	_, codes := e.enroll(t, e.signIn(t, "anna", "anna-password-1"), "anna-password-1")
	owner := &sess{e.srv, e.signIn(t, store.OwnerUser, "owner-password-1")}
	user := fmt.Sprintf("/api/v1/users/%d", anna)
	gone := func(what, pw string, change func()) {
		t.Helper()
		step := e.pending(t, "anna", pw)
		change()
		if p := e.code(t, step, codes[0]); p.header.Get("Location") != "/login" || p.cookie(authCookie) != nil {
			t.Errorf("after %s the pending sign-in lives: %d", what, p.code)
		}
	}
	gone("a password change", "anna-password-1", func() {
		owner.want(t, "POST", user+"/password", map[string]any{"password": "anna-password-2"}, 200)
	})
	gone("a block", "anna-password-2", func() {
		owner.want(t, "PATCH", user, map[string]any{"disabled": true}, 200)
	})
	owner.want(t, "PATCH", user, map[string]any{"disabled": false}, 200)
	gone("a reset", "anna-password-2", func() {
		owner.want(t, "DELETE", user+"/second-step", nil, 200)
	})
}
