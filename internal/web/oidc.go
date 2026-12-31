package web

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	oidcName     = "oidc"
	oidcStart    = "/login/oidc/start"
	oidcCallback = "/login/oidc/callback"
	oidcWait     = 10 * time.Minute
	oidcSkew     = time.Minute
	oidcMaxBody  = 1 << 20
	metaTTL      = time.Hour
	metaRetry    = 20 * time.Second
)

// OIDCConfig: an empty Issuer means there is no external sign-in.
type OIDCConfig struct {
	Issuer, ClientID, ClientSecret string
	// what the button says after "Log in with"
	Label string
	// the address people open the board at; the provider sends them back there
	PublicURL string
}

type oidcMeta struct {
	Issuer      string   `json:"issuer"`
	AuthURL     string   `json:"authorization_endpoint"`
	TokenURL    string   `json:"token_endpoint"`
	AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
}

type oidcProvider struct {
	cfg  OIDCConfig
	http *http.Client
	now  func() time.Time
	// signs the cookie of a sign-in under way; lives as long as the process
	key []byte

	// held while the provider is asked: the rest wait for that answer instead of asking too
	mu      sync.Mutex
	meta    *oidcMeta
	metaErr error
	askAt   time.Time
}

// Pending is what the browser keeps between leaving for the provider and coming back.
type oidcPending struct {
	State, Nonce, Verifier, Next string
	Expires                      int64
}

// NewOIDC checks the settings only: the provider is asked at the first sign-in, so the board starts without it.
func NewOIDC(c OIDCConfig) (RedirectProvider, error) {
	c.Issuer, c.ClientID, c.Label = strings.TrimSpace(c.Issuer), strings.TrimSpace(c.ClientID), strings.TrimSpace(c.Label)
	c.ClientSecret = strings.TrimSpace(c.ClientSecret)
	if c.ClientID == "" || c.ClientSecret == "" {
		return nil, errors.New("OIDC_ISSUER needs OIDC_CLIENT_ID and OIDC_CLIENT_SECRET")
	}
	if c.PublicURL == "" {
		return nil, errors.New("OIDC_ISSUER needs PUBLIC_URL: the provider sends people back to it")
	}
	if err := oidcURL(c.Issuer); err != nil {
		return nil, fmt.Errorf("OIDC_ISSUER: %w", err)
	}
	if err := oidcURL(c.PublicURL); err != nil {
		return nil, fmt.Errorf("PUBLIC_URL: %w", err)
	}
	if c.Label == "" {
		c.Label = "SSO"
	}
	p := &oidcProvider{cfg: c, now: time.Now, key: make([]byte, 32), http: &http.Client{Timeout: 10 * time.Second,
		// a redirect would carry the secret and the code to another address
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	rand.Read(p.key)
	return p, nil
}

// The signature of the ID token is not checked, so TLS is what vouches for it: plain http is for this machine only.
func oidcURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must look like https://id.example.com")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !loopbackName(u.Host)) {
		return errors.New("must be https")
	}
	return nil
}

func (p *oidcProvider) Name() string { return oidcName }

func (p *oidcProvider) Authenticate(*http.Request) (*Identity, error) { return nil, errBadLogin }

func (p *oidcProvider) OpenRoutes() []string {
	return []string{"GET " + oidcStart, "GET " + oidcCallback}
}

func (p *oidcProvider) Link() (path, label string) { return oidcStart, p.cfg.Label }

func (p *oidcProvider) Routes(mux Mux, try tryGate, done func(http.ResponseWriter, *http.Request, *Identity)) {
	mux.HandleFunc("GET /login/oidc/start", func(w http.ResponseWriter, r *http.Request) {
		next := safeNext(r.URL.Query().Get("next"))
		// the cookie of this address would not come back to PUBLIC_URL; "moved" stops a circle behind a proxy that rewrites Host
		if pub, err := url.Parse(p.cfg.PublicURL); err == nil && !strings.EqualFold(pub.Host, r.Host) && !r.URL.Query().Has("moved") {
			http.Redirect(w, r, p.cfg.PublicURL+oidcStart+"?"+url.Values{"next": {next}, "moved": {"1"}}.Encode(), http.StatusSeeOther)
			return
		}
		m, err := p.discover()
		if err != nil {
			done(w, r, nil)
			return
		}
		pend := oidcPending{State: rand.Text(), Nonce: rand.Text(), Verifier: rand.Text() + rand.Text(),
			Next: next, Expires: p.now().Add(oidcWait).Unix()}
		p.setCookie(w, p.seal(pend), int(oidcWait/time.Second))
		sum := sha256.Sum256([]byte(pend.Verifier))
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, withQuery(m.AuthURL, url.Values{
			"response_type": {"code"}, "client_id": {p.cfg.ClientID}, "redirect_uri": {p.redirectURI()}, "scope": {"openid"},
			"state": {pend.State}, "nonce": {pend.Nonce},
			"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		}), http.StatusSeeOther)
	})
	mux.HandleFunc("GET /login/oidc/callback", func(w http.ResponseWriter, r *http.Request) {
		pend, ok := p.pending(r)
		p.setCookie(w, "", -1)
		// any page can send a browser here: such an answer costs nothing and reaches nobody
		if !ok || !equalSecret(r.URL.Query().Get("state"), pend.State) {
			done(w, r, nil)
			return
		}
		refund, ok := try(r)
		if !ok {
			tooMany(w, r)
			return
		}
		sub, err := p.finish(r, pend)
		if err != nil {
			log.Printf("oidc: %v", err)
			done(w, r, nil)
			return
		}
		refund()
		done(w, r, &Identity{Subject: sub, Next: pend.Next})
	})
}

func (p *oidcProvider) finish(r *http.Request, pend oidcPending) (subject string, err error) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		return "", fmt.Errorf("the provider refused: %.100q %.300q", e, q.Get("error_description"))
	}
	if q.Get("code") == "" {
		return "", errors.New("the answer has no code")
	}
	return p.exchange(r.Context(), q.Get("code"), pend)
}

func (p *oidcProvider) redirectURI() string { return p.cfg.PublicURL + oidcCallback }

func withQuery(base string, v url.Values) string {
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + v.Encode()
}

func (p *oidcProvider) cookieName() string {
	if p.secure() {
		return hostCookiePrefix + "doska_oidc"
	}
	return "doska_oidc"
}

func (p *oidcProvider) secure() bool { return strings.HasPrefix(p.cfg.PublicURL, "https://") }

// Lax: the cookie has to come back with the redirect from the provider's site.
func (p *oidcProvider) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: p.cookieName(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.secure()})
}

func (p *oidcProvider) sign(payload string) string {
	m := hmac.New(sha256.New, p.key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (p *oidcProvider) seal(pend oidcPending) string {
	b, _ := json.Marshal(pend)
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + p.sign(payload)
}

func (p *oidcProvider) pending(r *http.Request) (pend oidcPending, ok bool) {
	ck, err := r.Cookie(p.cookieName())
	if err != nil {
		return pend, false
	}
	payload, sig, _ := strings.Cut(ck.Value, ".")
	if !equalSecret(sig, p.sign(payload)) {
		return pend, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || json.Unmarshal(b, &pend) != nil {
		return pend, false
	}
	return pend, p.now().Unix() < pend.Expires
}

// discover keeps the last good answer when the provider falls silent.
func (p *oidcProvider) discover() (*oidcMeta, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now().Before(p.askAt) {
		return p.meta, p.metaErr
	}
	m, err := p.ask()
	if err != nil {
		log.Printf("oidc: %v", err)
		p.askAt = p.now().Add(metaRetry)
		if p.meta == nil {
			p.metaErr = err
		}
		return p.meta, p.metaErr
	}
	p.meta, p.metaErr, p.askAt = m, nil, p.now().Add(metaTTL)
	return m, nil
}

// ask is not tied to the request: a closed tab must not count as a silent provider.
func (p *oidcProvider) ask() (*oidcMeta, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(p.cfg.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	m := &oidcMeta{}
	if err := p.call(req, m); err != nil {
		return nil, fmt.Errorf("settings of the provider: %w", err)
	}
	if strings.TrimRight(m.Issuer, "/") != strings.TrimRight(p.cfg.Issuer, "/") {
		return nil, fmt.Errorf("the provider calls itself %.200q, OIDC_ISSUER is %q", m.Issuer, p.cfg.Issuer)
	}
	for _, u := range []string{m.AuthURL, m.TokenURL} {
		base, _, _ := strings.Cut(u, "?")
		if err := oidcURL(base); err != nil {
			return nil, fmt.Errorf("address of the provider %.200q %w", u, err)
		}
	}
	return m, nil
}

func (p *oidcProvider) call(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, oidcMaxBody))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(b, &e)
		return fmt.Errorf("answered %d %.100q %.300q", resp.StatusCode, e.Error, e.Description)
	}
	return json.Unmarshal(b, out)
}

// exchange trades the code for the ID token and returns whose it is.
func (p *oidcProvider) exchange(ctx context.Context, code string, pend oidcPending) (string, error) {
	m, err := p.discover()
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {p.redirectURI()}, "code_verifier": {pend.Verifier}}
	// the standard's default is Basic; the other way only for whoever does not take it
	basic := len(m.AuthMethods) == 0 || slices.Contains(m.AuthMethods, "client_secret_basic")
	if !basic {
		form.Set("client_id", p.cfg.ClientID)
		form.Set("client_secret", p.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basic {
		req.SetBasicAuth(url.QueryEscape(p.cfg.ClientID), url.QueryEscape(p.cfg.ClientSecret))
	}
	var tok struct {
		IDToken string `json:"id_token"`
	}
	if err := p.call(req, &tok); err != nil {
		return "", fmt.Errorf("exchange of the code: %w", err)
	}
	return p.subject(tok.IDToken, m.Issuer, pend.Nonce)
}

type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(a))
}

// The token comes straight from the provider over TLS, and OpenID Connect Core 3.1.3.7 (6) lets TLS stand in for the
// check of its signature. A token that came any other way must never get here.
func (p *oidcProvider) subject(token, issuer, nonce string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("no ID token in the answer: is the scope openid allowed?")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("ID token: %w", err)
	}
	var c struct {
		Iss, Sub, Nonce, Azp string
		Aud                  audience
		Exp                  float64
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return "", fmt.Errorf("ID token: %w", err)
	}
	switch {
	case c.Iss != issuer:
		return "", fmt.Errorf("ID token of another issuer: %.200q", c.Iss)
	case !slices.Contains(c.Aud, p.cfg.ClientID), len(c.Aud) > 1 && c.Azp == "", c.Azp != "" && c.Azp != p.cfg.ClientID:
		return "", errors.New("ID token is meant for another application")
	case int64(c.Exp) <= p.now().Add(-oidcSkew).Unix():
		return "", errors.New("ID token is expired: check the clocks")
	case !equalSecret(c.Nonce, nonce):
		return "", errors.New("ID token of another sign-in")
	case strings.TrimSpace(c.Sub) == "":
		return "", errors.New("ID token names nobody")
	}
	return c.Sub, nil
}
