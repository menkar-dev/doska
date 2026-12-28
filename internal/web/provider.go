package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// учётку доска находит по привязке (provider, subject); Subject у встроенных — логин
type Identity struct {
	Provider string
	Subject  string
	Name     string
}

// Форма называет провайдера полем provider; без него — встроенный (пустой логин — общий токен). Ответ один на все отказы. Identity.Provider ставит доска, а не провайдер.
type IdentityProvider interface {
	Name() string
	Authenticate(r *http.Request) (*Identity, error)
}

// Свои адреса вешает под /login/<имя>/, по возврату зовёт done: сессию открывает доска. Без входа — только точные пары «МЕТОД путь» из OpenRoutes.
type RedirectProvider interface {
	IdentityProvider
	Routes(mux Mux, done func(http.ResponseWriter, *http.Request, *Identity))
	OpenRoutes() []string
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

// входит владельцем, пока у него нет пароля
type legacyProvider struct {
	auth  *service.AuthService
	token string
	off   bool // SharedOff
}

func (legacyProvider) Name() string { return service.ProviderLegacy }

func (p legacyProvider) Authenticate(r *http.Request) (*Identity, error) {
	pw := r.PostFormValue("password")
	if pw == "" {
		pw = r.PostFormValue("token")
	}
	if strings.TrimSpace(r.PostFormValue("username")) != "" || pw == "" || p.off {
		return nil, errBadLogin
	}
	u := p.auth.LegacyOwner(r.Context(), pw, func(s string) bool { return equalSecret(s, p.token) })
	if u == nil {
		return nil, errBadLogin
	}
	return &Identity{Provider: "legacy", Subject: u.Username, Name: u.Name}, nil
}

// не встроенные и без повторов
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

// иначе встроенный
func (c Config) provider(r *http.Request) IdentityProvider {
	switch name := r.PostFormValue("provider"); name {
	case "", service.ProviderBuiltin, service.ProviderLegacy:
		if strings.TrimSpace(r.PostFormValue("username")) == "" {
			return legacyProvider{c.auth, c.Token, c.sharedMode() == SharedOff}
		}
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

// провайдера подписывает доска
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
