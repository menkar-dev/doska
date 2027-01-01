package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// The account is found by the (provider, subject) binding. For built-in providers Subject is the login.
type Identity struct {
	Provider string
	Subject  string
	Name     string
	// where to go after an external sign-in, empty for the board
	Next string
}

// The form names the provider in the provider field, without it the built-in one. All refusals look alike.
// The board sets Identity.Provider, never the provider itself.
type IdentityProvider interface {
	Name() string
	Authenticate(r *http.Request) (*Identity, error)
}

// Routes go under /login/<name>/ and done is called on return, then the board opens the session.
// Without login only the exact "METHOD path" pairs of OpenRoutes answer.
type RedirectProvider interface {
	IdentityProvider
	Routes(mux Mux, try tryGate, done func(http.ResponseWriter, *http.Request, *Identity))
	OpenRoutes() []string
	Link() (path, label string)
}

// Takes a try of the caller's address like a wrong password does, ok is false with none left.
// A good answer refunds it.
type tryGate func(r *http.Request) (refund func(), ok bool)

func (c Config) externalTry(r *http.Request) (func(), bool) {
	if c.Limiter == nil {
		return func() {}, true
	}
	key := limitKey(c.clientIP(r))
	return func() { c.Limiter.Refund(key) }, c.Limiter.Acquire(key)
}

var errBadLogin = errors.New("bad login")

type builtinProvider struct{ auth *service.AuthService }

func (builtinProvider) Name() string { return service.ProviderBuiltin }

func (p builtinProvider) Authenticate(r *http.Request) (*Identity, error) {
	name := strings.TrimSpace(r.PostFormValue("username"))
	u, err := p.auth.Authenticate(r.Context(), name, r.PostFormValue("password"))
	if err != nil {
		return nil, errBadLogin
	}
	return &Identity{Provider: "builtin", Subject: u.Username, Name: u.Name}, nil
}

// not built-in and no duplicates
func checkProviders(ps []IdentityProvider) error {
	seen := map[string]bool{service.ProviderBuiltin: true, service.ProviderLegacy: true}
	for _, p := range ps {
		if n := p.Name(); n == "" || seen[n] {
			return fmt.Errorf("провайдер входа %q: имя пустое, встроенное или повторяется", n)
		}
		seen[p.Name()] = true
	}
	return nil
}

func openSet(providers []IdentityProvider) (map[string]bool, error) {
	set := map[string]bool{}
	for _, o := range openRoutes {
		set[o] = true
	}
	for _, p := range providers {
		rp, ok := p.(RedirectProvider)
		if !ok {
			continue
		}
		for _, o := range rp.OpenRoutes() {
			_, path, _ := strings.Cut(o, " ")
			if !strings.HasPrefix(path, "/login/"+p.Name()+"/") {
				return nil, fmt.Errorf("провайдер входа %q: открытый адрес %q вне /login/%s/", p.Name(), o, p.Name())
			}
			set[o] = true
		}
	}
	return set, nil
}

// else the built-in one
func (c Config) provider(r *http.Request) IdentityProvider {
	switch name := r.PostFormValue("provider"); name {
	case "", service.ProviderBuiltin:
		return builtinProvider{c.auth}
	default:
		for _, p := range c.Providers {
			if p.Name() == name {
				return p
			}
		}
		return nil
	}
}

// the board signs the provider
func (c Config) resolve(r *http.Request, p IdentityProvider, id *Identity) *service.UserDTO {
	if id == nil {
		return nil
	}
	u, ok := c.auth.UserForIdentity(r.Context(), p.Name(), id.Subject)
	if !ok {
		return nil
	}
	return u
}

func (c Config) identify(r *http.Request) *service.UserDTO {
	p := c.provider(r)
	if p == nil {
		return nil
	}
	id, err := p.Authenticate(r)
	if err != nil {
		return nil
	}
	return c.resolve(r, p, id)
}
