package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Пользователи, уведомления и разбор ссылок: решения на фейках, без базы. Пароли выдуманные.

type fakeUsers struct {
	admin    bool
	rows     map[int64]*fakeUser
	authors  map[string]bool
	calls    []string
	hashed   []string
	projects map[string]bool
}

type fakeUser struct {
	name, role string
	disabled   bool
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{admin: true, rows: map[int64]*fakeUser{}, authors: map[string]bool{}, projects: map[string]bool{"infra": true}}
}

func (f *fakeUsers) call(s string) { f.calls = append(f.calls, s) }

func (f *fakeUsers) RequireAdmin(context.Context) error { return RequireAdmin(f.admin) }
func (f *fakeUsers) Hash(pw string) (string, error) {
	f.hashed = append(f.hashed, pw)
	return "h:" + pw, nil
}
func (f *fakeUsers) Who(context.Context) string { return "alice" }
func (f *fakeUsers) CheckProject(_ context.Context, k string) error {
	if !f.projects[k] {
		return i18n.NotFound("err.nf.project", k)
	}
	return nil
}
func (f *fakeUsers) CheckUser(_ context.Context, id int64) error {
	if f.rows[id] == nil {
		return i18n.NotFound("err.nf.user_id", id)
	}
	return nil
}
func (f *fakeUsers) HasPassword(context.Context, string) (bool, error) { return false, nil }
func (f *fakeUsers) Write(_ context.Context, fn func(UserTx) error) error {
	return fn(f)
}

func (f *fakeUsers) UsernameTaken(ctx context.Context, name string) (bool, error) {
	for _, u := range f.rows {
		if u.name == name {
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeUsers) AuthorTaken(ctx context.Context, name string) (bool, error) {
	return f.authors[name], nil
}
func (f *fakeUsers) InsertUser(ctx context.Context, name, _, _, role string) (int64, error) {
	id := int64(len(f.rows) + 1)
	f.rows[id] = &fakeUser{name: name, role: role}
	f.call("insert:" + name)
	return id, nil
}
func (f *fakeUsers) UserState(ctx context.Context, id int64) (string, bool, bool, error) {
	u := f.rows[id]
	if u == nil {
		return "", false, false, nil
	}
	return u.role, u.disabled, true, nil
}
func (f *fakeUsers) OtherAdmins(ctx context.Context, except int64) (int, error) {
	n := 0
	for id, u := range f.rows {
		if id != except && u.role == RoleAdmin && !u.disabled {
			n++
		}
	}
	return n, nil
}
func (f *fakeUsers) SetUserName(ctx context.Context, id int64, n string) error {
	f.rows[id].name = n
	f.call("name")
	return nil
}
func (f *fakeUsers) SetUserRole(ctx context.Context, id int64, r string) error {
	f.rows[id].role = r
	f.call("role")
	return nil
}
func (f *fakeUsers) SetUserDisabled(ctx context.Context, id int64, d bool) error {
	f.rows[id].disabled = d
	f.call("disabled")
	return nil
}
func (f *fakeUsers) RevokeSessions(context.Context, int64) error { f.call("revoke"); return nil }
func (f *fakeUsers) SetPasswordHash(ctx context.Context, name, _ string) (bool, error) {
	for _, u := range f.rows {
		if u.name == name {
			f.call("password")
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeUsers) ReplaceMember(ctx context.Context, p string, _ int64, role string) error {
	f.call("member:" + p + ":" + role)
	return nil
}
func (f *fakeUsers) Audit(ctx context.Context, _, subject string, e i18n.M) error {
	f.call("audit:" + subject + ":" + e.Key)
	return nil
}

func wantErr(t *testing.T, err error, kind error, what string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: ждали %v, получили %v", what, kind, err)
	}
}

func TestCheckPassword(t *testing.T) {
	for pw, ok := range map[string]bool{"": false, "1234567": false, "12345678": true, strings.Repeat("p", 72): true, strings.Repeat("p", 73): false} {
		if err := CheckPassword(pw); (err == nil) != ok {
			t.Errorf("пароль длины %d: %v", len(pw), err)
		}
	}
}

func TestCreateUserRules(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	in := UserInput{Username: " Dana ", Name: " Дана ", Password: "fake-pass-1234"}
	f.admin = false
	if _, err := CreateUser(ctx, f, in); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("не администратор: %v", err)
	}
	f.admin = true
	for _, bad := range []UserInput{
		{Username: "a", Password: "fake-pass-1234"},
		{Username: "Bad Name", Password: "fake-pass-1234"},
		{Username: "dana", Role: "root", Password: "fake-pass-1234"},
		{Username: "dana", Password: "short"},
	} {
		_, err := CreateUser(ctx, f, bad)
		wantErr(t, err, i18n.ErrInvalid, bad.Username)
	}
	if len(f.hashed) != 0 {
		t.Fatalf("пароль хэшируется только после правил: %v", f.hashed)
	}
	id, err := CreateUser(ctx, f, in)
	if err != nil || id != 1 || f.rows[1].name != "dana" || f.rows[1].role != RoleMember {
		t.Fatalf("создание: %d %v %+v", id, err, f.rows[1])
	}
	_, err = CreateUser(ctx, f, UserInput{Username: "DANA", Password: "fake-pass-1234"})
	wantErr(t, err, i18n.ErrConflict, "повтор имени")
	f.authors["claude-dev"] = true
	_, err = CreateUser(ctx, f, UserInput{Username: "claude-dev", Password: "fake-pass-1234"})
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
	wantErr(t, SetPassword(ctx, f, "dana", "short"), i18n.ErrInvalid, "короткий")
	wantErr(t, SetPassword(ctx, f, "nobody", "fake-pass-1234"), i18n.ErrNotFound, "нет такого")
	f.calls = nil
	if err := SetPassword(ctx, f, " Dana ", "fake-pass-1234"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "password,audit:user:dana:au.user_password" {
		t.Fatalf("смена пароля: %s", got)
	}

	f.admin = false
	if err := SetMember(ctx, f, "infra", 1, RoleEditor); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("не администратор: %v", err)
	}
	f.admin = true
	wantErr(t, SetMember(ctx, f, "infra", 1, "admin"), i18n.ErrInvalid, "роль в проекте")
	wantErr(t, SetMember(ctx, f, "ghost", 1, RoleEditor), i18n.ErrNotFound, "нет проекта")
	wantErr(t, SetMember(ctx, f, "infra", 9, RoleEditor), i18n.ErrNotFound, "нет пользователя")
	f.calls = nil
	if err := SetMember(ctx, f, "infra", 1, ""); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "member:infra:,audit:project:infra:au.user_access" {
		t.Fatalf("снятие доступа: %s", got)
	}
}

type fakeNotify struct {
	checked string
	marked  int
	err     error
}

func (f *fakeNotify) Addressee(_ context.Context, who string) string { return who }
func (f *fakeNotify) CheckWrite(context.Context, int64) error        { return f.err }
func (f *fakeNotify) MarkRead(_ context.Context, who string, ids []int64, all bool) (int, error) {
	f.checked = who
	f.marked = len(ids)
	return f.marked, nil
}
func (f *fakeNotify) SetWatch(_ context.Context, _ int64, who string, _ bool) ([]Watcher, error) {
	f.checked = who
	return []Watcher{{Who: who}}, nil
}

func TestMarkReadRules(t *testing.T) {
	ctx := context.Background()
	f := &fakeNotify{}
	_, err := MarkRead(ctx, f, " ", []int64{1}, false)
	wantErr(t, err, i18n.ErrInvalid, "нет адресата")
	_, err = MarkRead(ctx, f, "claude-ba", nil, false)
	wantErr(t, err, i18n.ErrInvalid, "ни номеров, ни all")
	_, err = MarkRead(ctx, f, "claude-ba", make([]int64, NotifyMax*5+1), false)
	wantErr(t, err, i18n.ErrInvalid, "слишком много")
	if n, err := MarkRead(ctx, f, "me", []int64{1, 2}, false); err != nil || n != 2 || f.checked != Owner {
		t.Fatalf("me — владелец: %d %v %q", n, err, f.checked)
	}
	if _, err := MarkRead(ctx, f, "claude-ba", nil, true); err != nil {
		t.Fatalf("all без номеров: %v", err)
	}
}

func TestWatchRules(t *testing.T) {
	ctx := context.Background()
	f := &fakeNotify{err: i18n.Forbidden("err.forbidden.read_only", "infra")}
	if _, err := Watch(ctx, f, 1, "claude-ba", true); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("права проверяются первыми: %v", err)
	}
	f.err = nil
	for _, who := range []string{"", "  ", "api", "неизвестно", strings.Repeat("я", 65)} {
		_, err := Watch(ctx, f, 1, who, true)
		wantErr(t, err, i18n.ErrInvalid, who)
	}
	ws, err := Watch(ctx, f, 1, "owner", true)
	if err != nil || len(ws) != 1 || f.checked != Owner {
		t.Fatalf("owner — владелец: %v %v %q", ws, err, f.checked)
	}
	if _, err := Watch(ctx, f, 1, strings.Repeat("я", 64), true); err != nil {
		t.Fatalf("64 символа допустимы: %v", err)
	}
}

type fakeRefs struct {
	bySeq   map[string]int64
	old     map[string]int64
	sprints map[string]string // имя → состояние; ключ «#n» — по номеру
	active  int64
	next    int64
}

func (f *fakeRefs) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	id, ok := f.bySeq[prefix+"-"+itoa(seq)]
	return id, ok, nil
}
func (f *fakeRefs) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	id, ok := f.old[key]
	return id, ok, nil
}
func (f *fakeRefs) ActiveSprint(ctx context.Context) (int64, string, bool, error) {
	return f.active, "active", f.active != 0, nil
}
func (f *fakeRefs) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return f.next, "planned", f.next != 0, nil
}
func (f *fakeRefs) SprintByID(ctx context.Context, id int64) (string, bool, error) {
	s, ok := f.sprints["#"+itoa(id)]
	return s, ok, nil
}
func (f *fakeRefs) SprintByName(ctx context.Context, name string) (int64, string, bool, error) {
	s, ok := f.sprints[name]
	return 7, s, ok, nil
}
func (f *fakeRefs) OpenSprintNames(ctx context.Context) []string { return []string{"S1", "S2"} }

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestResolveRef(t *testing.T) {
	f := &fakeRefs{bySeq: map[string]int64{"DX-1": 11}, old: map[string]int64{"DV-2": 22}}
	for ref, want := range map[string]int64{"5": 5, "#5": 5, " #5 ": 5, "DX-1": 11, "dx-1": 11, "DX-001": 11, "DV-2": 22} {
		if got, err := ResolveRef(context.Background(), f, ref); err != nil || got != want {
			t.Errorf("%q → %d %v, ждали %d", ref, got, err, want)
		}
	}
	for ref, kind := range map[string]error{"": i18n.ErrInvalid, "0": i18n.ErrInvalid, "-5": i18n.ErrInvalid, "abc": i18n.ErrInvalid,
		"DX-0": i18n.ErrInvalid, "DX1": i18n.ErrInvalid, "ZZ-9": i18n.ErrNotFound, "99999999999999999999": i18n.ErrInvalid} {
		if _, err := ResolveRef(context.Background(), f, ref); !errors.Is(err, kind) {
			t.Errorf("%q: %v, ждали %v", ref, err, kind)
		}
	}
	if NormKeyRef(" #tsk-012 ") != "TSK-12" || NormKeyRef("abc") != "ABC" {
		t.Errorf("NormKeyRef: %q %q", NormKeyRef(" #tsk-012 "), NormKeyRef("abc"))
	}
}

func TestResolveAny(t *testing.T) {
	r := func(ref string) (int64, error) { return int64(len(ref)), nil }
	for v, want := range map[any]int64{nil: 0, 5.0: 5, int64(6): 6, 7: 7, "": 0, "  ": 0, "DX-1": 4} {
		if got, err := ResolveAny(v, r); err != nil || got != want {
			t.Errorf("%v → %d %v, ждали %d", v, got, err, want)
		}
	}
	for _, v := range []any{1.5, -1.0, true, []int{1}, map[string]any{}} {
		if _, err := ResolveAny(v, r); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%v: %v", v, err)
		}
	}
}

func TestResolveSprint(t *testing.T) {
	f := &fakeRefs{sprints: map[string]string{"S1": "planned", "Old": "closed", "#3": "planned", "#4": "closed"}}
	for _, none := range []string{"", " 0 ", "NONE", "-", "Backlog"} {
		if got, err := ResolveSprint(context.Background(), f, none); err != nil || got != nil {
			t.Errorf("%q: %v %v", none, got, err)
		}
	}
	for _, bad := range []string{"active", "current", "next", "ghost", "#9", "9", "Old", "#4"} {
		if _, err := ResolveSprint(context.Background(), f, bad); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	f.active, f.next = 5, 6
	for ref, want := range map[string]int64{"Active": 5, "current": 5, "NEXT": 6, "S1": 7, "#3": 3, "3": 3} {
		if got, err := ResolveSprint(context.Background(), f, ref); err != nil || got == nil || *got != want {
			t.Errorf("%q: %v %v, ждали %d", ref, got, err, want)
		}
	}
}
