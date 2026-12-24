package issue

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func (f *fakeUsers) UserByIdentity(_ context.Context, provider, subject string) (*User, bool, error) {
	if id, ok := f.identities[provider+"\x00"+subject]; ok {
		return f.model(id, f.rows[id]), true, nil
	}
	return nil, false, nil
}

func (f *fakeUsers) IdentitiesOf(_ context.Context, id int64) ([]Identity, error) {
	var out []Identity
	for k, v := range f.identities {
		if p, s, _ := strings.Cut(k, "\x00"); v == id {
			out = append(out, Identity{Provider: p, Subject: s, UserID: v})
		}
	}
	return out, nil
}

func (f *fakeUsers) InsertIdentity(_ context.Context, id int64, provider, subject string) error {
	if f.identities == nil {
		f.identities = map[string]int64{}
	}
	f.identities[provider+"\x00"+subject] = id
	return nil
}

func (f *fakeUsers) DeleteIdentity(_ context.Context, id int64, provider, subject string) (bool, error) {
	k := provider + "\x00" + subject
	if f.identities[k] != id {
		return false, nil
	}
	delete(f.identities, k)
	return true, nil
}

func TestLoginUserNeedsBinding(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "ada", role: RoleAdmin}
	f.rows[2] = &fakeUser{name: "owner", role: RoleAdmin, kind: KindOwner}
	f.rows[3] = &fakeUser{name: "~bot", role: RoleMember, kind: KindAgent}
	f.rows[4] = &fakeUser{name: "dan", role: RoleMember, disabled: true}
	for id, name := range map[int64]string{1: "ada", 2: "owner", 3: "~bot", 4: "dan"} {
		Must(f.InsertIdentity(ctx, id, ProviderBuiltin, name))
		Must(f.InsertIdentity(ctx, id, "oidc", "ext-"+name))
	}
	login := func(provider, subject string) string {
		u, found, err := LoginUser(ctx, f, provider, subject)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			return ""
		}
		return u.Username
	}
	for _, c := range []struct{ provider, subject, want string }{
		{"builtin", "ada", "ada"}, {"legacy", "owner", "owner"}, {"oidc", "ext-ada", "ada"},
		{"oidc", "ada", ""}, {"ldap", "ada", ""}, {"ldap", "ext-ada", ""}, {"oidc", "EXT-ADA", ""},
		{"oidc", "ext-owner", ""}, {"builtin", "~bot", ""}, {"oidc", "ext-dan", ""}, {"builtin", "ext-ada", ""},
	} {
		if got := login(c.provider, c.subject); got != c.want {
			t.Errorf("%s/%s: %q, ждали %q", c.provider, c.subject, got, c.want)
		}
	}
}

func Must(err error) {
	if err != nil {
		panic(err)
	}
}

func TestBindIdentity(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "ada", role: RoleAdmin}
	f.rows[2] = &fakeUser{name: "eve", role: RoleMember}
	f.rows[3] = &fakeUser{name: "owner", role: RoleAdmin, kind: KindOwner}
	f.rows[4] = &fakeUser{name: "~bot", role: RoleMember, kind: KindAgent}

	Must(BindIdentity(ctx, f, 1, "oidc", "sub-1"))
	Must(BindIdentity(ctx, f, 1, "oidc", "sub-1"))
	// пробелы по краям второй привязки не делают и входу не мешают
	Must(BindIdentity(ctx, f, 1, "oidc", " sub-1\t"))
	if u, found, err := LoginUser(ctx, f, "oidc", "sub-1 "); err != nil || !found || u.Username != "ada" {
		t.Errorf("вход с пробелами: %v %v %v", u, found, err)
	}
	if err := BindIdentity(ctx, f, 2, "oidc", " sub-1"); !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("чужая личность: %v", err)
	}
	for name, err := range map[string]error{
		"builtin": BindIdentity(ctx, f, 2, "builtin", "ada"), "legacy": BindIdentity(ctx, f, 2, "legacy", "owner"),
		"пустой провайдер": BindIdentity(ctx, f, 2, "", "x"), "пустой subject": BindIdentity(ctx, f, 2, "oidc", "  "),
		"владелец": BindIdentity(ctx, f, 3, "oidc", "o"), "агент": BindIdentity(ctx, f, 4, "oidc", "a"),
		"builtin снять": UnbindIdentity(ctx, f, 1, "builtin", "ada"),
	} {
		if !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := BindIdentity(ctx, f, 99, "oidc", "x"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет пользователя: %v", err)
	}
	if err := UnbindIdentity(ctx, f, 2, "oidc", "sub-1"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("снять чужую: %v", err)
	}
	Must(UnbindIdentity(ctx, f, 1, "oidc", "sub-1"))
	if got := []string{"audit:user:ada:au.identity_bound", "audit:user:ada:au.identity_unbound"}; !slices.Contains(f.calls, got[0]) || !slices.Contains(f.calls, got[1]) {
		t.Errorf("журнал: %v", f.calls)
	}
}
