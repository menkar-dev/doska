package web

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Пароль владельца, заданный при прежнем минимуме, пускает дальше, а DOSKA_ADMIN_PASSWORD доске, где пароль уже
// есть, не мешает, какой бы длины он ни был.
func TestShorterOwnerPasswordKeepsWorking(t *testing.T) {
	srv, st := usersServer(t)
	hash, err := st.Hasher().Hash("eight-ch")
	store.Must(t, err)
	_, err = st.DB.ExecContext(context.Background(), `UPDATE users SET pw_hash = ? WHERE username = ?`, hash, store.OwnerUser)
	store.Must(t, err)
	mustLogin(t, srv, "owner", "eight-ch")
	if set, err := service.New(st).Users().SeedOwnerPassword(context.Background(), "short"); set || err != nil {
		t.Errorf("пароль уже есть: %v %v", set, err)
	}
}

// На новой доске короткий DOSKA_ADMIN_PASSWORD — отказ.
func TestShortAdminPasswordRefusedOnNewBoard(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	t.Cleanup(func() { st.Close() })
	users := service.New(st).Users()
	if _, err := users.SeedOwnerPassword(context.Background(), "elevenchars"); err == nil {
		t.Error("11 знаков приняты")
	}
	if set, err := users.SeedOwnerPassword(context.Background(), "twelve-chars"); !set || err != nil {
		t.Errorf("12 знаков: %v %v", set, err)
	}
}

// Отвязка личности закрывает входы пользователя, в том числе открытые через неё.
func TestUnbindIdentityClosesSessions(t *testing.T) {
	srv, st := providerServer(t, Config{Providers: []IdentityProvider{fakeRedirect{}}})
	bindIdentity(t, srv, st, "alice", "fake", "ext-alice")
	resp, err := noRedirect().Get(srv.URL + "/login/fake/callback?sub=ext-alice")
	store.Must(t, err)
	resp.Body.Close()
	ck := authCookieOf(resp)
	if ck == nil {
		t.Fatalf("вход через провайдера: %d", resp.StatusCode)
	}
	external := &sess{srv, ck}
	external.want(t, "GET", "/api/v1/ping", nil, 204)
	alice, err := st.UserByName(context.Background(), "alice")
	store.Must(t, err)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "DELETE", "/api/v1/users/"+jsonID(alice.ID)+"/identities?provider=fake&subject=ext-alice", nil, 200)
	external.want(t, "GET", "/api/v1/ping", nil, 401)
}
