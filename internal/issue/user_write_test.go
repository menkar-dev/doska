package issue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The passwords are made up.

type fakeUsers struct {
	rows       map[int64]*fakeUser
	authors    map[string]bool
	calls      []string
	hashed     []string
	burned     int
	tokens     *fakeTokens
	identities map[string]int64
}

type fakeUser struct {
	name, role, hash string
	kind, author     string
	disabled         bool
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{rows: map[int64]*fakeUser{}, authors: map[string]bool{}, tokens: newFakeTokens()}
}

func (f *fakeUsers) call(s string) { f.calls = append(f.calls, s) }

func (f *fakeUsers) Hash(pw string) (string, error) {
	f.hashed = append(f.hashed, pw)
	return "h:" + pw, nil
}
func (f *fakeUsers) Verify(hash, pw string) bool { return hash == "h:"+pw }
func (f *fakeUsers) Burn(string)                 { f.burned++ }

func (f *fakeUsers) Write(_ context.Context, fn func(UserUnit) error) error { return fn(f) }
func (f *fakeUsers) UserTx() UserTx                                         { return f }
func (f *fakeUsers) SessionTx() SessionTx                                   { return fakeSessions{f} }
func (f *fakeUsers) TokenTx() TokenTx                                       { return f.tokens }
func (f *fakeUsers) AgentTx() AgentTx                                       { return noAliases{} }

func (f *fakeUsers) SecondStepTx() SecondStepTx { return noSecondStep{} }
func (f *fakeUsers) RunTx() RunTx               { return noLaunchers{} }
func (f *fakeUsers) TaskScope() Tx              { return nil }
func (f *fakeUsers) Rights() PermissionRepo     { return nil }

type noLaunchers struct{ RunTx }

func (noLaunchers) SetLauncher(context.Context, int64, bool, string, string) (bool, error) {
	return false, nil
}

type noAliases struct{ AgentTx }

func (noAliases) AgentByID(context.Context, int64) (*Agent, bool, error) { return nil, false, nil }
func (f *fakeUsers) Audit(_ context.Context, _, subject string, e i18n.M) error {
	f.call("audit:" + subject + ":" + e.Key)
	return nil
}

func (f *fakeUsers) model(id int64, u *fakeUser) *User {
	kind, author := u.kind, u.author
	if kind == "" {
		kind = KindHuman
	}
	if author == "" {
		author = u.name
	}
	return &User{ID: id, Username: u.name, Author: author, Kind: kind, Role: u.role, Disabled: u.disabled, HasPassword: u.hash != ""}
}

func (f *fakeUsers) Users(context.Context) ([]*User, error) { return nil, nil }
func (f *fakeUsers) UserByName(_ context.Context, name string) (*User, bool, error) {
	for id, u := range f.rows {
		if u.name == name {
			return f.model(id, u), true, nil
		}
	}
	return nil, false, nil
}
func (f *fakeUsers) UserByID(_ context.Context, id int64) (*User, bool, error) {
	if u := f.rows[id]; u != nil {
		return f.model(id, u), true, nil
	}
	return nil, false, nil
}
func (f *fakeUsers) UserByAuthor(_ context.Context, author string) (*User, bool, error) {
	for id, u := range f.rows {
		if m := f.model(id, u); m.Author == author {
			return m, true, nil
		}
	}
	return nil, false, nil
}
func (f *fakeUsers) OwnerRow(_ context.Context) (*User, bool, error) {
	for id, u := range f.rows {
		if u.kind == KindOwner {
			return f.model(id, u), true, nil
		}
	}
	return nil, false, nil
}
func (f *fakeUsers) CredentialsOf(ctx context.Context, name string) (Credentials, bool, error) {
	u, ok, _ := f.UserByName(ctx, name)
	if !ok {
		return Credentials{}, false, nil
	}
	return Credentials{User: u, Hash: f.rows[u.ID].hash}, true, nil
}
func (f *fakeUsers) Memberships(context.Context, int64) (map[string]string, error) {
	return map[string]string{"infra": RoleViewer}, nil
}
func (f *fakeUsers) Members(context.Context, string) ([]*Member, error) { return nil, nil }
func (f *fakeUsers) OtherAdmins(_ context.Context, except int64) (int, error) {
	n := 0
	for id, u := range f.rows {
		if id != except && u.role == RoleAdmin && !u.disabled {
			n++
		}
	}
	return n, nil
}
func (f *fakeUsers) AuthorTaken(_ context.Context, name string) (bool, error) {
	return f.authors[name], nil
}
func (f *fakeUsers) LastSeen(context.Context) (map[int64]string, error) { return nil, nil }

func (f *fakeUsers) InsertUser(_ context.Context, name, _, hash, role string) (int64, error) {
	id := int64(len(f.rows) + 1)
	f.rows[id] = &fakeUser{name: name, role: role, hash: hash}
	f.call("insert:" + name)
	return id, nil
}
func (f *fakeUsers) InsertOwnerRow(_ context.Context, name, author, _ string) (int64, error) {
	id := int64(len(f.rows) + 1)
	f.rows[id] = &fakeUser{name: name, author: author, kind: KindOwner, role: RoleAdmin}
	f.call("owner:" + name)
	return id, nil
}

func (f *fakeUsers) InsertAgent(ctx context.Context, author string) (int64, bool, error) {
	if _, found, _ := f.UserByAuthor(ctx, author); found {
		return 0, false, nil
	}
	id := int64(len(f.rows) + 1)
	f.rows[id] = &fakeUser{name: "~" + author, author: author, kind: KindAgent, role: RoleMember}
	f.call("agent:" + author)
	return id, true, nil
}
func (f *fakeUsers) SetUserName(_ context.Context, id int64, n string) error {
	f.rows[id].name = n
	f.call("name")
	return nil
}
func (f *fakeUsers) SetUserLang(context.Context, int64, string) error {
	f.call("lang")
	return nil
}
func (f *fakeUsers) SetUserRole(_ context.Context, id int64, r string) error {
	f.rows[id].role = r
	f.call("role")
	return nil
}
func (f *fakeUsers) SetUserDisabled(_ context.Context, id int64, d bool) error {
	f.rows[id].disabled = d
	f.call("disabled")
	return nil
}
func (f *fakeUsers) SetPasswordHash(_ context.Context, id int64, hash string) error {
	f.rows[id].hash = hash
	f.call("password")
	return nil
}
func (f *fakeUsers) DirectMember(context.Context, string, int64) (string, string, error) {
	return "", "", nil
}

func (f *fakeUsers) ReplaceMember(_ context.Context, p string, _ int64, role string) error {
	f.call("member:" + p + ":" + role)
	return nil
}

type fakeSessions struct{ f *fakeUsers }

func (s fakeSessions) LiveSession(context.Context, string, time.Time) (Session, bool, error) {
	return Session{}, false, nil
}
func (s fakeSessions) SetSessionExpiry(context.Context, string, time.Time) error { return nil }
func (s fakeSessions) InsertSession(_ context.Context, x Session) error {
	s.f.call("session:" + x.ID[:0])
	return nil
}
func (s fakeSessions) DeleteExpired(context.Context, time.Time) error {
	s.f.call("expired")
	return nil
}
func (s fakeSessions) DeleteSession(context.Context, string) error                  { s.f.call("close"); return nil }
func (s fakeSessions) DeleteOtherUserSessions(context.Context, int64, string) error { return nil }
func (s fakeSessions) CountWrongOnPending(context.Context, string) (int, error)     { return 0, nil }
func (s fakeSessions) TakeSession(context.Context, string) (bool, error)            { return false, nil }

type noSecondStep struct{ SecondStepTx }

func (noSecondStep) SecondStepOf(context.Context, int64) (SecondStep, bool, error) {
	return SecondStep{}, false, nil
}

func (s fakeSessions) DeleteUserSessions(context.Context, int64) error {
	s.f.call("revoke")
	return nil
}

func TestCreateUserRules(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	in := UserInput{Username: " Dana ", Name: " Дана ", Password: "fake-pass-1234"}
	for _, bad := range []UserInput{
		{Username: "a", Password: "fake-pass-1234"},
		{Username: "Bad Name", Password: "fake-pass-1234"},
		{Username: "dana", Role: "root", Password: "fake-pass-1234"},
		{Username: "dana", Password: "short"},
	} {
		_, err := CreateUser(ctx, f, f, bad)
		wantErr(t, err, i18n.ErrInvalid, bad.Username)
	}
	if len(f.hashed) != 0 {
		t.Fatalf("пароль хэшируется только после правил: %v", f.hashed)
	}
	id, err := CreateUser(ctx, f, f, in)
	if err != nil || id != 1 || f.rows[1].name != "dana" || f.rows[1].role != RoleMember || f.rows[1].hash != "h:fake-pass-1234" {
		t.Fatalf("создание: %d %v %+v", id, err, f.rows[1])
	}
	_, err = CreateUser(ctx, f, f, UserInput{Username: "DANA", Password: "fake-pass-1234"})
	wantErr(t, err, i18n.ErrConflict, "повтор имени")
	f.authors["claude-dev"] = true
	_, err = CreateUser(ctx, f, f, UserInput{Username: "claude-dev", Password: "fake-pass-1234"})
	wantErr(t, err, i18n.ErrConflict, "имя агента")
	if got := f.calls[len(f.calls)-1]; got != "audit:user:dana:au.user_created" {
		t.Fatalf("журнал: %v", f.calls)
	}
}

func TestUpdateUserKeepsLastAdmin(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "root", role: RoleAdmin}
	f.rows[2] = &fakeUser{name: "dana", role: RoleMember}
	member, yes := RoleMember, true
	wantErr(t, UpdateUser(ctx, f, 1, UserPatch{Role: &member}), i18n.ErrConflict, "понизить последнего")
	wantErr(t, UpdateUser(ctx, f, 1, UserPatch{Disabled: &yes}), i18n.ErrConflict, "отключить последнего")
	wantErr(t, UpdateUser(ctx, f, 9, UserPatch{Disabled: &yes}), i18n.ErrNotFound, "нет такого")
	root := "root2"
	bad := "root"
	wantErr(t, UpdateUser(ctx, f, 2, UserPatch{Role: &bad}), i18n.ErrInvalid, "неизвестная роль")
	f.calls = nil
	if err := UpdateUser(ctx, f, 2, UserPatch{Name: &root, Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	want := "name,disabled,revoke,audit:user:2:au.user_changed"
	if got := strings.Join(f.calls, ","); got != want {
		t.Fatalf("порядок записей: %s, ждали %s", got, want)
	}
	admin := RoleAdmin
	no := false
	if err := UpdateUser(ctx, f, 2, UserPatch{Role: &admin, Disabled: &no}); err != nil {
		t.Fatal(err)
	}
	if err := UpdateUser(ctx, f, 1, UserPatch{Role: &member}); err != nil {
		t.Fatalf("второй администратор есть, но отказ: %v", err)
	}
}

func TestSetPasswordAndMember(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "dana", role: RoleMember}
	wantErr(t, SetPassword(ctx, f, f, "dana", "short", true), i18n.ErrInvalid, "короткий")
	wantErr(t, SetPassword(ctx, f, f, "nobody", "fake-pass-1234", true), i18n.ErrNotFound, "нет такого")
	f.calls = nil
	if err := SetPassword(ctx, f, f, " Dana ", "fake-pass-1234", true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "password,revoke,audit:user:dana:au.user_password" {
		t.Fatalf("смена пароля: %s", got)
	}

	projectOK := func(_ context.Context, k string) error {
		if k != "infra" {
			return i18n.NotFound("err.nf.project", k)
		}
		return nil
	}
	wantErr(t, SetMember(ctx, f, f, projectOK, "infra", 1, "admin"), i18n.ErrInvalid, "роль в проекте")
	wantErr(t, SetMember(ctx, f, f, projectOK, "ghost", 1, RoleEditor), i18n.ErrNotFound, "нет проекта")
	wantErr(t, SetMember(ctx, f, f, projectOK, "infra", 9, RoleEditor), i18n.ErrNotFound, "нет пользователя")
	f.calls = nil
	if err := SetMember(ctx, f, f, projectOK, "infra", 1, ""); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "member:infra:,audit:project:infra:au.user_access" {
		t.Fatalf("снятие доступа: %s", got)
	}
}

func TestSeedOwnerPasswordOnce(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: OwnerUser, role: RoleAdmin, kind: KindOwner, author: DefaultOwnerAuthor}
	if set, err := SeedOwnerPassword(ctx, f, f, f, ""); err != nil || set {
		t.Fatalf("пустой пароль не ставится: %v %v", set, err)
	}
	if set, err := SeedOwnerPassword(ctx, f, f, f, "fake-env-1234"); err != nil || !set {
		t.Fatalf("первый раз: %v %v", set, err)
	}
	if set, _ := SeedOwnerPassword(ctx, f, f, f, "fake-env-5678"); set || f.rows[1].hash != "h:fake-env-1234" {
		t.Fatalf("пароль затёрт: %v %q", set, f.rows[1].hash)
	}
	g := newFakeUsers()
	wantErr(t, func() error { _, err := SeedOwnerPassword(ctx, g, g, g, "fake-env-1234"); return err }(), i18n.ErrNotFound, "нет owner")
}

func TestAuthenticateTreatsFailuresAlike(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "dana", role: RoleMember, hash: "h:fake-pass-1234"}
	f.rows[2] = &fakeUser{name: "off", role: RoleMember, hash: "h:fake-pass-1234", disabled: true}
	f.rows[3] = &fakeUser{name: "nopw", role: RoleMember}
	if u, err := Authenticate(ctx, f, f, " DANA ", "fake-pass-1234"); err != nil || u.ID != 1 || f.burned != 0 {
		t.Fatalf("верный вход: %v %v", u, err)
	}
	for name, pw := range map[string]string{"dana": "wrong", "off": "fake-pass-1234", "nopw": "", "ghost": "x"} {
		if _, err := Authenticate(ctx, f, f, name, pw); !errors.Is(err, ErrBadLogin) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f.burned != 2 {
		t.Errorf("холостое сравнение нужно, когда сравнивать нечего (нет такого, пустой хэш): %d", f.burned)
	}
}

func TestOwnerFirstPassword(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: OwnerUser, role: RoleAdmin, kind: KindOwner, author: DefaultOwnerAuthor}
	for _, c := range []context.Context{ctx, WithPrincipal(ctx, &Principal{Owner: true, Admin: true, Name: "owner"})} {
		wantErr(t, SetPassword(c, f, f, OwnerUser, "fake-first-pass", true), i18n.ErrForbidden, "первый пароль owner")
	}
	if _, err := OpenSession(ctx, f, 1, true, time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("вход по токену, пока пароля нет: %v", err)
	}
	if err := SetPasswordOnServer(ctx, f, f, OwnerUser, "fake-first-pass", true); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(ctx, f, 1, true, time.Now(), time.Now().Add(time.Hour)); !errors.Is(err, ErrBadLogin) {
		t.Fatalf("вход по токену после пароля: %v", err)
	}
	if err := SetPassword(WithPrincipal(ctx, &Principal{Owner: true, Admin: true, Name: "owner"}), f, f, OwnerUser, "fake-next-pass", true); err != nil {
		t.Fatalf("owner меняет свой пароль: %v", err)
	}
	wantErr(t, SetPassword(ctx, f, f, OwnerUser, "fake-other-pass", true), i18n.ErrForbidden, "только он сам")
}

func TestOpenSessionOrder(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	id, err := OpenSession(ctx, f, 1, false, time.Now(), time.Now().Add(time.Hour))
	if err != nil || len(id) != 32 {
		t.Fatalf("вход: %q %v", id, err)
	}
	if got := strings.Join(f.calls, ","); got != "expired,session:" {
		t.Fatalf("сначала уборка истёкших: %s", got)
	}
}

func TestPrincipalRights(t *testing.T) {
	var none *Principal
	if !none.CanSee("x") || !none.CanWrite("x") || !none.IsAdmin() || none.VisibleKeys() != nil {
		t.Error("без принципала видно и можно всё")
	}
	ed := &Principal{Name: "a", Roles: map[string]string{"infra": RoleEditor, "doc": RoleViewer}}
	if !ed.CanSee("doc") || ed.CanWrite("doc") || !ed.CanWrite("infra") || !ed.CanSee(NoProject) || ed.CanWrite(NoProject) || ed.SeesAll() || ed.IsAdmin() {
		t.Error("права по ролям")
	}
	wantErr(t, ed.Require(PermEdit, "none"), i18n.ErrNotFound, "невидимый проект")
	wantErr(t, ed.Require(PermEdit, "doc"), i18n.ErrForbidden, "читатель")
	if ed.Require(PermEdit, "infra") != nil {
		t.Error("редактору можно")
	}
	all := &Principal{Rights: ComputeRights(RightsFacts{Admin: true})}
	off := &Principal{Rights: ComputeRights(RightsFacts{Disabled: true})}
	if !all.SeesAll() || off.SeesAll() || off.CanSee(NoProject) || off.VisibleKeys() == nil || len(off.VisibleKeys()) != 0 {
		t.Error("видит всё — без условия, отключённый — ничего")
	}
	if len(ed.VisibleKeys()) != 3 || (&Principal{Admin: true}).VisibleKeys() != nil {
		t.Error("видимые ключи")
	}
}

func TestCreateAgent(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "mia", author: "mia", role: RoleMember}
	id, err := CreateAgent(ctx, f, "  bot-docs ", "", "")
	if err != nil || id == 0 {
		t.Fatalf("агент: %d %v", id, err)
	}
	if u := f.rows[id]; u.kind != KindAgent || u.author != "bot-docs" || u.role != RoleMember || u.hash != "" {
		t.Fatalf("запись агента: %+v", u)
	}
	log := strings.Join(f.calls, " ")
	if !strings.Contains(log, "au.agent_created") || strings.Contains(strings.ToLower(log), "member") {
		t.Fatalf("журнал и участие: %s", log)
	}
	for _, name := range []string{"bot-docs", "mia", "MIA", "owner", "me", Owner()} {
		if _, err := CreateAgent(ctx, f, name, "", ""); i18n.ErrCode(err) != 409 {
			t.Errorf("%q: %v, ждали 409", name, err)
		}
	}
	for _, name := range []string{"", "   ", strings.Repeat("x", 201)} {
		if _, err := CreateAgent(ctx, f, name, "", ""); i18n.ErrCode(err) != 400 {
			t.Errorf("%q: %v, ждали 400", name, err)
		}
	}
}
