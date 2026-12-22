package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// Identity — кто вошёл, по словам провайдера: Subject — логин в справочнике доски, Name — отображаемое имя.
type Identity struct {
	Provider string
	Subject  string
	Name     string
}

// IdentityProvider — источник входа в интерфейс. Форма входа опрашивает провайдеры по порядку: (nil, nil) —
// форма не для этого провайдера, ошибка — вход не удался (ответ один на все причины).
type IdentityProvider interface {
	Name() string
	Authenticate(r *http.Request) (*Identity, error)
}

// RedirectProvider — провайдер с внешней страницей входа (OIDC и т. п.). Свои адреса он вешает под
// /login/<имя>/ (они открыты без входа) и по возврату зовёт done: сессию открывает доска.
type RedirectProvider interface {
	IdentityProvider
	Routes(mux *http.ServeMux, done func(http.ResponseWriter, *http.Request, *Identity))
}

var errBadLogin = errors.New("bad login")

// builtinProvider — логин и пароль из справочника доски.
type builtinProvider struct{ auth *service.AuthService }

func (builtinProvider) Name() string { return "builtin" }

func (p builtinProvider) Authenticate(r *http.Request) (*Identity, error) {
	name := strings.TrimSpace(r.PostFormValue("username"))
	if name == "" {
		return nil, nil
	}
	u, err := p.auth.Authenticate(r.Context(), name, r.PostFormValue("password"))
	if err != nil {
		return nil, errBadLogin
	}
	return &Identity{Provider: "builtin", Subject: u.Username, Name: u.Name}, nil
}

// legacyProvider — общий токен в поле пароля при пустом логине; входит владельцем, пока у него нет пароля.
type legacyProvider struct {
	auth  *service.AuthService
	token string
}

func (legacyProvider) Name() string { return "legacy" }

func (p legacyProvider) Authenticate(r *http.Request) (*Identity, error) {
	pw := r.PostFormValue("password")
	if pw == "" {
		pw = r.PostFormValue("token")
	}
	if strings.TrimSpace(r.PostFormValue("username")) != "" || pw == "" {
		return nil, nil
	}
	u := p.auth.LegacyOwner(r.Context(), pw, func(s string) bool { return equalSecret(s, p.token) })
	if u == nil {
		return nil, errBadLogin
	}
	return &Identity{Provider: "legacy", Subject: u.Username, Name: u.Name}, nil
}

// providers — встроенные провайдеры и добавленные в Config.
func (c Config) providers() []IdentityProvider {
	return append([]IdentityProvider{builtinProvider{c.auth}, legacyProvider{c.auth, c.Token}}, c.Providers...)
}

// identify — первый провайдер, узнавший форму; nil — вход не удался.
func (c Config) identify(r *http.Request) *service.UserDTO {
	for _, p := range c.providers() {
		id, err := p.Authenticate(r)
		if err != nil {
			return nil
		}
		if id != nil {
			u, ok := c.auth.UserForIdentity(r.Context(), id.Subject)
			if !ok {
				return nil
			}
			return u
		}
	}
	return nil
}
