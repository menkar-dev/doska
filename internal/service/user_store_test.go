package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Сервисы пользователей и входа на настоящей базе: права, JSON-форма DTO без секретов, вход и сессии.
// Пароли выдуманные.

const fakePW = "fake-pass-1234"

func TestUserServiceLifecycle(t *testing.T) {
	defer store.FastPasswords()()
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	svc := New(st)
	us := svc.Users()

	u, err := us.Create(ctx, UserInputDTO{Username: " Dana ", Name: "Дана", Password: fakePW})
	store.Must(t, err)
	b, _ := json.Marshal(u)
	var keys map[string]any
	store.Must(t, json.Unmarshal(b, &keys))
	for _, k := range []string{"id", "username", "author", "kind", "name", "role", "disabled", "has_password", "created_at"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("в JSON пользователя нет поля %q: %s", k, b)
		}
	}
	if len(keys) != 9 || strings.Contains(string(b), fakePW) || strings.Contains(string(b), "$2") {
		t.Errorf("в JSON пользователя лишнее или секрет: %s", b)
	}
	if u.Username != "dana" || u.Role != "member" || !u.HasPassword {
		t.Errorf("создан %+v", u)
	}
	if _, err := us.Create(ctx, UserInputDTO{Username: "DANA", Password: fakePW}); !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("дубль имени — конфликт: %v", err)
	}
	if _, err := us.ByID(ctx, 999); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет такого: %v", err)
	}
	if !us.Exists(ctx, " Dana ") || us.Exists(ctx, "nobody") {
		t.Error("Exists")
	}
	if !us.OwnerWithoutPassword(ctx) {
		t.Error("у owner нет пароля")
	}
	if set, err := us.SeedOwnerPassword(ctx, fakePW); err != nil || !set || us.OwnerWithoutPassword(ctx) {
		t.Errorf("пароль owner из окружения: %v %v", set, err)
	}

	// Участники: проект должен существовать, роль — из списка.
	ps := svc.Projects()
	_, err = ps.Create(ctx, ProjectInputDTO{Key: "web", Name: store.Ptr("Веб"), Author: "claude-a"})
	store.Must(t, err)
	if err := us.SetMember(ctx, "ghost", u.ID, "editor"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет проекта: %v", err)
	}
	if err := us.SetMember(ctx, "web", u.ID, "admin"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("роль в проекте: %v", err)
	}
	store.Must(t, us.SetMember(ctx, "web", u.ID, "editor"))
	ms, err := us.Members(ctx, "web")
	store.Must(t, err)
	// Владелец — участник нового проекта по умолчанию (администратор).
	roles := map[string]string{}
	for _, m := range ms {
		roles[m.Username] = m.Role
	}
	if len(ms) != 2 || roles["dana"] != "editor" || roles["owner"] == "" {
		t.Errorf("участники: %v", roles)
	}
	if _, err := us.Members(ctx, "ghost"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("участники несуществующего проекта: %v", err)
	}
}

// Не администратор не видит и не правит пользователей; список и участники отвечают отказом, а не пустотой.
func TestUserServiceAdminOnly(t *testing.T) {
	defer store.FastPasswords()()
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	us := svc.Users()
	admin := t.Context()
	u, err := us.Create(admin, UserInputDTO{Username: "dana", Password: fakePW})
	store.Must(t, err)
	_, err = svc.Projects().Create(admin, ProjectInputDTO{Key: "web", Name: store.Ptr("Веб"), Author: "claude-a"})
	store.Must(t, err)

	member := WithPrincipal(t.Context(), &Principal{UserID: u.ID, Name: "dana", Roles: map[string]string{"web": RoleEditor}})
	forbidden := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("%s: ждали отказ в праве, получили %v", what, err)
		}
	}
	_, err = us.List(member)
	forbidden("список", err)
	_, err = us.Members(member, "web")
	forbidden("участники", err)
	_, err = us.Create(member, UserInputDTO{Username: "eve", Password: fakePW})
	forbidden("создание", err)
	_, err = us.Update(member, u.ID, UserPatchDTO{Name: store.Ptr("x")})
	forbidden("правка", err)
	forbidden("участие", us.SetMember(member, "web", u.ID, "viewer"))
	if RequireAdmin(member) == nil || IsAdmin(member) || RequireAdmin(admin) != nil {
		t.Error("RequireAdmin по принципалу")
	}
}

func TestAuthServiceLoginAndSessions(t *testing.T) {
	defer store.FastPasswords()()
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	svc := New(st)
	us, auth := svc.Users(), svc.Auth()
	u, err := us.Create(ctx, UserInputDTO{Username: "dana", Password: fakePW})
	store.Must(t, err)

	token := func(p string) bool { return p == "fake-service-token" }
	if got, err := auth.Authenticate(ctx, " Dana ", fakePW); err != nil || got.ID != u.ID {
		t.Errorf("вход по паролю: %+v %v", got, err)
	}
	if _, err := auth.Authenticate(ctx, "dana", "wrong-pass-1234"); err == nil {
		t.Error("неверный пароль вошёл")
	}
	if _, err := auth.Authenticate(ctx, "ghost", fakePW); err == nil {
		t.Error("чужой логин вошёл")
	}
	if _, ok := auth.UserForIdentity(ctx, "ldap", "dana"); ok {
		t.Error("вход по логину без привязки")
	}
	store.Must(t, us.BindIdentity(ctx, u.ID, "ldap", "uid=dana"))
	if got, ok := auth.UserForIdentity(ctx, "ldap", "uid=dana"); !ok || got.ID != u.ID {
		t.Errorf("учётка провайдера: %+v", got)
	}
	if _, ok := auth.UserForIdentity(ctx, ProviderBuiltin, "ghost"); ok {
		t.Error("неизвестный логин провайдера")
	}
	// Владельца называют только встроенные провайдеры.
	if _, ok := auth.UserForIdentity(ctx, "ldap", OwnerUser); ok {
		t.Error("чужой провайдер назвал владельца")
	}
	if _, ok := auth.UserForIdentity(ctx, ProviderBuiltin, OwnerUser); !ok {
		t.Error("встроенный провайдер не назвал владельца")
	}
	// Пока у owner нет пароля, общий токен — вход владельца; с паролем — нет.
	if o := auth.LegacyOwner(ctx, "fake-service-token", token); o == nil || o.Username != OwnerUser {
		t.Errorf("общий токен: %+v", o)
	}
	if auth.LegacyOwner(ctx, "other", token) != nil {
		t.Error("чужой токен пустил")
	}
	store.Must(t, us.SetPasswordOnServer(ctx, OwnerUser, fakePW, true))
	if auth.LegacyOwner(ctx, "fake-service-token", token) != nil {
		t.Error("с паролем у owner токен не пускает")
	}

	now := time.Now()
	id, err := auth.OpenSession(ctx, u.ID, false, now, now.Add(time.Hour))
	store.Must(t, err)
	// Истёкший проверяется до живого: обращение к живому входу отодвигает срок.
	if _, ok := auth.SessionUser(ctx, id, now.Add(2*time.Hour)); ok {
		t.Error("истёкший вход жив")
	}
	if su, ok := auth.SessionUser(ctx, id, now); !ok || su.ID != u.ID {
		t.Errorf("живой вход: %+v %v", su, ok)
	}
	p, err := auth.PrincipalFor(ctx, u)
	if err != nil || p.UserID != u.ID || p.Admin || p.Name != "dana" {
		t.Errorf("принципал: %+v %v", p, err)
	}
	// Смена пароля гасит входы пользователя; выход отзывает один.
	store.Must(t, us.SetPassword(ctx, "dana", "another-pass-1234", true))
	if _, ok := auth.SessionUser(ctx, id, now); ok {
		t.Error("вход пережил смену пароля")
	}
	id2, _ := auth.OpenSession(ctx, u.ID, false, now, now.Add(time.Hour))
	store.Must(t, auth.CloseSession(ctx, id2))
	if _, ok := auth.SessionUser(ctx, id2, now); ok {
		t.Error("вход пережил выход")
	}
	// Отключение гасит входы и закрывает вход паролем.
	yes := true
	id3, _ := auth.OpenSession(ctx, u.ID, false, now, now.Add(time.Hour))
	_, err = us.Update(ctx, u.ID, UserPatchDTO{Disabled: &yes})
	store.Must(t, err)
	if _, ok := auth.SessionUser(ctx, id3, now); ok {
		t.Error("вход отключённого жив")
	}
	if _, err := auth.Authenticate(ctx, "dana", "another-pass-1234"); !errors.Is(err, issue.ErrBadLogin) {
		t.Errorf("отключённый вошёл: %v", err)
	}
}
