package web

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// An identity provider that answers whatever the test tells it to.
type fakeIDP struct {
	*httptest.Server
	claims    map[string]any
	methods   []string
	issuer    string
	nonce     string
	challenge string
	used      map[string]bool
	basic     bool
	exchanges int
	asked     int
	moveTo    string
}

func newIDP(t *testing.T) *fakeIDP {
	t.Helper()
	f := &fakeIDP{claims: map[string]any{}, used: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		f.asked++
		json.NewEncoder(w).Encode(map[string]any{"issuer": f.issuer, "authorization_endpoint": f.URL + "/auth?tenant=a",
			"token_endpoint": f.URL + "/token", "token_endpoint_auth_methods_supported": f.methods})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if f.exchanges++; f.moveTo != "" {
			http.Redirect(w, r, f.moveTo, http.StatusTemporaryRedirect)
			return
		}
		id, secret, basic := r.BasicAuth()
		if f.basic = basic; !basic {
			id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
		}
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		code := r.PostFormValue("code")
		if id != "doska" || secret != "s3cret%2F" && basic || secret != "s3cret/" && !basic || f.used[code] ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		f.used[code] = true
		c := map[string]any{"iss": f.issuer, "sub": "ext-1", "aud": "doska", "nonce": f.nonce, "exp": time.Now().Add(time.Minute).Unix()}
		for k, v := range f.claims {
			c[k] = v
		}
		b, _ := json.Marshal(c)
		json.NewEncoder(w).Encode(map[string]any{"id_token": "e30." + base64.RawURLEncoding.EncodeToString(b) + ".c2ln"})
	})
	f.Server = httptest.NewServer(mux)
	f.issuer = f.URL
	t.Cleanup(f.Close)
	return f
}

type oidcBoard struct {
	idp *fakeIDP
	srv *httptest.Server
}

func newOIDCBoard(t *testing.T, cfg Config) oidcBoard {
	t.Helper()
	idp := newIDP(t)
	p, err := NewOIDC(OIDCConfig{Issuer: idp.URL, ClientID: "doska", ClientSecret: "s3cret/", Label: "Keycloak", PublicURL: "http://localhost:8095"})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = []IdentityProvider{p}
	srv, st := providerServer(t, cfg)
	bindIdentity(t, srv, st, "alice", "oidc", "ext-1")
	return oidcBoard{idp, srv}
}

func (b oidcBoard) get(t *testing.T, path string, cookies []*http.Cookie) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", b.srv.URL+path, nil)
	req.Host = "localhost:8095"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := noRedirect().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// leaves for the provider and returns the state and the cookie
func (b oidcBoard) start(t *testing.T, next string) (string, []*http.Cookie) {
	t.Helper()
	resp, body := b.get(t, oidcStart+"?next="+url.QueryEscape(next), nil)
	loc, err := resp.Location()
	if err != nil {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}
	q := loc.Query()
	b.idp.nonce, b.idp.challenge = q.Get("nonce"), q.Get("code_challenge")
	if !strings.HasPrefix(loc.String(), b.idp.URL+"/auth?tenant=a&") || q.Get("redirect_uri") != "http://localhost:8095/login/oidc/callback" ||
		q.Get("scope") != "openid" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "doska" {
		t.Fatalf("where to: %s", loc)
	}
	return q.Get("state"), resp.Cookies()
}

func back(state, code string) string {
	return oidcCallback + "?" + url.Values{"state": {state}, "code": {code}}.Encode()
}

func TestOIDCSignIn(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	if _, page := b.get(t, "/login?next=%2Fbacklog", nil); !strings.Contains(page, `href="/login/oidc/start?next=%2Fbacklog"`) || !strings.Contains(page, "Keycloak") {
		t.Errorf("no button on the sign-in page: %s", page)
	}
	for _, methods := range [][]string{nil, {"client_secret_post"}} {
		board := newOIDCBoard(t, Config{})
		board.idp.methods = methods
		state, cookies := board.start(t, "/backlog?q=1")
		if c := cookies[0]; !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie: %+v", c)
		}
		resp, _ := board.get(t, back(state, "code-1"), cookies)
		ck := authCookieOf(resp)
		if resp.StatusCode != 303 || resp.Header.Get("Location") != "/backlog?q=1" || ck == nil {
			t.Fatalf("%v: %d %s", methods, resp.StatusCode, resp.Header.Get("Location"))
		}
		if board.idp.basic != (methods == nil) {
			t.Errorf("%v: basic %v", methods, board.idp.basic)
		}
		(&sess{board.srv, ck}).want(t, "GET", "/api/meta", nil, 200)
	}
}

func TestOIDCNextStaysOnTheBoard(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	state, cookies := b.start(t, "//evil.example")
	if resp, _ := b.get(t, back(state, "c"), cookies); resp.Header.Get("Location") != "/" {
		t.Errorf("sent to %s", resp.Header.Get("Location"))
	}
}

func TestOIDCUnlinkedPersonSeesTheIdentifier(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	b.idp.claims["sub"] = "stranger<b>"
	state, cookies := b.start(t, "/")
	resp, page := b.get(t, back(state, "c"), cookies)
	if resp.StatusCode != 401 || authCookieOf(resp) != nil || !strings.Contains(page, "stranger&lt;b&gt;") {
		t.Errorf("%d %s", resp.StatusCode, page)
	}
}

func TestOIDCRefusesBadTokens(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	for name, claims := range map[string]map[string]any{
		"nonce":        {"nonce": "other"},
		"no nonce":     {"nonce": ""},
		"issuer":       {"iss": "https://evil.example"},
		"audience":     {"aud": "other"},
		"no audience":  {"aud": nil},
		"other azp":    {"azp": "other"},
		"many, no azp": {"aud": []string{"doska", "other"}},
		"expired":      {"exp": time.Now().Add(-2 * time.Minute).Unix()},
		"no expiry":    {"exp": nil},
		"nobody":       {"sub": " "},
		"not a string": {"sub": 5},
	} {
		b.idp.claims = claims
		state, cookies := b.start(t, "/")
		if resp, _ := b.get(t, back(state, name), cookies); resp.StatusCode != 401 || authCookieOf(resp) != nil {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	b.idp.claims = map[string]any{"aud": []string{"other", "doska"}, "azp": "doska"}
	state, cookies := b.start(t, "/")
	if resp, _ := b.get(t, back(state, "good"), cookies); authCookieOf(resp) == nil {
		t.Errorf("a good token with two audiences: %d", resp.StatusCode)
	}
}

func TestOIDCRefusesForgedAnswers(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	state, cookies := b.start(t, "/")
	stateB, cookiesB := b.start(t, "/")
	asked := b.idp.exchanges
	forged := *cookies[0]
	forged.Value = "e30." + strings.SplitN(forged.Value, ".", 2)[1]
	for name, c := range map[string]struct {
		path    string
		cookies []*http.Cookie
	}{
		"no cookie":        {back(state, "c"), nil},
		"another state":    {back("x", "c"), cookies},
		"no state":         {back("", "c"), cookies},
		"another sign-in":  {back(state, "c"), cookiesB},
		"forged cookie":    {back("", "c"), []*http.Cookie{&forged}},
		"provider refused": {oidcCallback + "?error=access_denied&state=" + stateB, cookiesB},
		"no code":          {back(stateB, ""), cookiesB},
	} {
		if resp, _ := b.get(t, c.path, c.cookies); resp.StatusCode != 401 || authCookieOf(resp) != nil {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if b.idp.exchanges != asked {
		t.Errorf("a forged answer reached the provider %d times", b.idp.exchanges-asked)
	}
	resp, _ := b.get(t, back(stateB, "once"), cookiesB)
	if authCookieOf(resp) == nil {
		t.Fatalf("the real answer: %d", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "doska_oidc" && c.MaxAge >= 0 {
			t.Error("the cookie of the sign-in outlives it")
		}
	}
}

func TestOIDCAnswersAreLimited(t *testing.T) {
	b := newOIDCBoard(t, Config{Limiter: NewLimiter(2, time.Hour)})
	for range 3 { // good ones give the try back
		state, cookies := b.start(t, "/")
		if resp, _ := b.get(t, back(state, state), cookies); authCookieOf(resp) == nil {
			t.Fatalf("a good sign-in: %d", resp.StatusCode)
		}
	}
	for range 5 { // an answer nobody waits for costs nothing: any page can send a browser here
		if resp, _ := b.get(t, back("x", "c"), nil); resp.StatusCode != 401 {
			t.Fatalf("an answer without a sign-in: %d", resp.StatusCode)
		}
	}
	b.idp.claims["nonce"] = "other"
	for i, want := range []int{401, 401, 429} {
		state, cookies := b.start(t, "/")
		if resp, _ := b.get(t, back(state, state), cookies); resp.StatusCode != want {
			t.Errorf("wrong token %d: %d", i+1, resp.StatusCode)
		}
	}
}

func TestOIDCAsksASilentProviderOnce(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	b.idp.issuer = "https://evil.example"
	for range 5 {
		if resp, _ := b.get(t, oidcStart, nil); resp.StatusCode != 401 {
			t.Errorf("another issuer: %d", resp.StatusCode)
		}
	}
	if b.idp.asked != 1 {
		t.Errorf("asked %d times", b.idp.asked)
	}
}

func TestOIDCKeepsTheLastGoodAnswer(t *testing.T) {
	idp := newIDP(t)
	rp, err := NewOIDC(OIDCConfig{Issuer: idp.URL + "/", ClientID: "doska", ClientSecret: "s", PublicURL: "http://localhost:8095"})
	if err != nil {
		t.Fatal(err)
	}
	p, now := rp.(*oidcProvider), time.Now()
	p.now = func() time.Time { return now }
	if _, err := p.discover(); err != nil {
		t.Fatalf("an issuer with a slash at the end: %v", err)
	}
	idp.Close()
	now = now.Add(2 * metaTTL)
	if m, err := p.discover(); err != nil || m == nil {
		t.Errorf("the last good answer is lost: %v", err)
	}
}

func TestOIDCSendsToItsOwnAddress(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	at := func(path string) string {
		resp, err := noRedirect().Get(b.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.Header.Get("Location")
	}
	if got := at(oidcStart + "?next=%2Fbacklog"); got != "http://localhost:8095/login/oidc/start?moved=1&next=%2Fbacklog" {
		t.Errorf("from another address: %s", got)
	}
	if got := at(oidcStart + "?moved=1"); !strings.HasPrefix(got, b.idp.URL+"/auth") {
		t.Errorf("a circle: %s", got)
	}
}

func TestOIDCCookieOfAnHTTPSBoard(t *testing.T) {
	rp, err := NewOIDC(OIDCConfig{Issuer: "https://id.example", ClientID: "a", ClientSecret: "b", PublicURL: "https://board.example"})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	rp.(*oidcProvider).setCookie(w, "v", 60)
	if c := w.Result().Cookies()[0]; !strings.HasPrefix(c.Name, "__Host-") || !c.Secure || c.Path != "/" || c.Domain != "" {
		t.Errorf("cookie: %+v", c)
	}
}

func TestOIDCDoesNotCarryTheSecretElsewhere(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	b := newOIDCBoard(t, Config{})
	b.idp.moveTo = other.URL
	state, cookies := b.start(t, "/")
	if resp, _ := b.get(t, back(state, "c"), cookies); authCookieOf(resp) != nil || reached {
		t.Errorf("followed a redirect with the code: %d, reached %v", resp.StatusCode, reached)
	}
}

func TestOIDCDisabledPersonStaysOut(t *testing.T) {
	idp := newIDP(t)
	p, err := NewOIDC(OIDCConfig{Issuer: idp.URL, ClientID: "doska", ClientSecret: "s3cret/", PublicURL: "http://localhost:8095"})
	if err != nil {
		t.Fatal(err)
	}
	srv, st := providerServer(t, Config{Providers: []IdentityProvider{p}})
	bindIdentity(t, srv, st, "alice", "oidc", "ext-1")
	a, err := st.UserByName(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := st.UpdateUser(t.Context(), a.ID, store.UserPatch{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	b := oidcBoard{idp, srv}
	state, cookies := b.start(t, "/")
	if resp, _ := b.get(t, back(state, "c"), cookies); resp.StatusCode != 401 || authCookieOf(resp) != nil {
		t.Errorf("a disabled person: %d", resp.StatusCode)
	}
}

func TestOIDCProviderIsDown(t *testing.T) {
	b := newOIDCBoard(t, Config{})
	b.idp.Close()
	if resp, page := b.get(t, oidcStart, nil); resp.StatusCode != 401 || !strings.Contains(page, `name="password"`) {
		t.Errorf("the provider is down: %d", resp.StatusCode)
	}
}

func TestOIDCSettings(t *testing.T) {
	good := OIDCConfig{Issuer: "https://id.example/realms/a", ClientID: "a", ClientSecret: "b", PublicURL: "https://board.example"}
	if _, err := NewOIDC(good); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*OIDCConfig){
		"no client":  func(c *OIDCConfig) { c.ClientID = "" },
		"no secret":  func(c *OIDCConfig) { c.ClientSecret = " " },
		"no address": func(c *OIDCConfig) { c.PublicURL = "" },
		"http":       func(c *OIDCConfig) { c.Issuer = "http://id.example" },
		"http board": func(c *OIDCConfig) { c.PublicURL = "http://board.example" },
		"not a URL":  func(c *OIDCConfig) { c.Issuer = "id.example" },
	} {
		c := good
		change(&c)
		if _, err := NewOIDC(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNoOIDCNoButtonNoRoutes(t *testing.T) {
	srv, _ := providerServer(t, Config{})
	b := oidcBoard{srv: srv}
	if _, page := b.get(t, "/login", nil); strings.Contains(page, "/login/oidc/") || strings.Contains(page, `class="sso"`) {
		t.Error("a button without a provider")
	}
	resp, _ := b.get(t, oidcStart, nil)
	none, _ := b.get(t, "/login/none/start", nil)
	if resp.StatusCode != none.StatusCode || len(resp.Cookies()) != 0 {
		t.Errorf("the route exists: %d, an unknown one answers %d", resp.StatusCode, none.StatusCode)
	}
}

func TestOIDCStillAsksTheSecondStep(t *testing.T) {
	idp := newIDP(t)
	p, err := NewOIDC(OIDCConfig{Issuer: idp.URL, ClientID: "doska", ClientSecret: "s3cret/", PublicURL: "http://localhost:8095"})
	if err != nil {
		t.Fatal(err)
	}
	e := newSecondEnv(t, testSecretKey, func(c *Config) { c.Providers = []IdentityProvider{p} })
	if _, err := e.st.CreateUser(t.Context(), store.UserInput{Username: "alice", Password: "alice-password-1"}); err != nil {
		t.Fatal(err)
	}
	bindIdentity(t, e.srv, e.st, "alice", "oidc", "ext-1")
	d, _ := e.enroll(t, e.signIn(t, "alice", "alice-password-1"), "alice-password-1")
	b := oidcBoard{idp, e.srv}
	state, cookies := b.start(t, "/backlog")
	resp, _ := b.get(t, back(state, "c"), cookies)
	if !strings.HasPrefix(resp.Header.Get("Location"), "/login/code") || authCookieOf(resp) != nil {
		t.Fatalf("no second step: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	step := answer{cookies: resp.Cookies()}.cookie(stepCookie)
	if step == nil {
		t.Fatal("no cookie of the second step")
	}
	if a := e.code(t, step, d.next()); a.code != 303 || a.cookie(authCookie) == nil {
		t.Errorf("the code after an external sign-in: %d", a.code)
	}
}
