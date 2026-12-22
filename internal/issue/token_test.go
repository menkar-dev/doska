package issue

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Личные токены, справочник агентов и владелец: решения на фейках портов, имена выдуманные.

type fakeTokens struct {
	rows    map[int64]*APIToken
	hashes  map[int64]string
	touched int
	legacy  map[string]int64
}

func newFakeTokens() *fakeTokens {
	return &fakeTokens{rows: map[int64]*APIToken{}, hashes: map[int64]string{}, legacy: map[string]int64{}}
}

func (f *fakeTokens) TokenByPrefix(_ context.Context, prefix string) (*APIToken, string, bool, error) {
	for id, t := range f.rows {
		if t.Prefix == prefix {
			c := *t
			return &c, f.hashes[id], true, nil
		}
	}
	return nil, "", false, nil
}
func (f *fakeTokens) TokenByID(_ context.Context, id int64) (*APIToken, bool, error) {
	if t := f.rows[id]; t != nil {
		c := *t
		return &c, true, nil
	}
	return nil, false, nil
}
func (f *fakeTokens) Tokens(context.Context, int64) ([]*APIToken, error)  { return nil, nil }
func (f *fakeTokens) LegacyUsage(context.Context) ([]*LegacyUse, error) { return nil, nil }
func (f *fakeTokens) InsertToken(_ context.Context, t APIToken, hash string) (int64, error) {
	t.ID = int64(len(f.rows) + 1)
	f.rows[t.ID], f.hashes[t.ID] = &t, hash
	return t.ID, nil
}
func (f *fakeTokens) RevokeToken(_ context.Context, id int64, at string) error {
	f.rows[id].RevokedAt = at
	return nil
}
func (f *fakeTokens) TouchToken(_ context.Context, id int64, at string) error {
	f.rows[id].LastUsedAt = at
	f.touched++
	return nil
}
func (f *fakeTokens) PruneLegacyUsage(context.Context, string) error { return nil }
func (f *fakeTokens) AddLegacyUsage(_ context.Context, author string, n int64, _, _ string) error {
	f.legacy[author] += n
	return nil
}

var tokNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestIssueTokenStoresOnlyHash(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: "~bot", author: "bot-alpha", kind: KindAgent, role: RoleMember}
	it, err := IssueToken(ctx, f, f, 1, "ci", "", tokNow)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(it.Secret, TokenScheme+it.Token.Prefix+"_") || len(it.Secret) != len(TokenScheme)+12+1+64 {
		t.Fatalf("форма токена: %q", it.Secret)
	}
	stored := f.tokens.hashes[it.Token.ID]
	if strings.Contains(it.Secret, stored) || len(stored) != 64 || strings.Contains(stored, it.Secret[len(it.Secret)-64:]) {
		t.Fatalf("хранится не хэш: %q", stored)
	}
	if want := []string{"audit:user:1:au.token_issued"}; strings.Join(f.calls, ",") != want[0] {
		t.Fatalf("аудит: %v", f.calls)
	}
	u, ok := TokenUser(ctx, f, f.tokens, f, it.Secret, tokNow)
	if !ok || u.Author != "bot-alpha" {
		t.Fatalf("токен не пускает: %v %v", u, ok)
	}
	if f.tokens.touched != 1 {
		t.Fatal("last_used_at не отмечен")
	}
	if _, ok := TokenUser(ctx, f, f.tokens, f, it.Secret, tokNow.Add(10*time.Second)); !ok || f.tokens.touched != 1 {
		t.Fatalf("отметка чаще минуты: %d", f.tokens.touched)
	}
	bad := it.Secret[:len(it.Secret)-1] + "0"
	if bad == it.Secret {
		bad = it.Secret[:len(it.Secret)-1] + "1"
	}
	for name, raw := range map[string]string{"чужой секрет": bad, "чужой префикс": TokenScheme + strings.Repeat("a", 12) + it.Secret[len(TokenScheme)+12:],
		"обрезан": it.Secret[:len(it.Secret)-2], "общий": "shared-token"} {
		if _, ok := TokenUser(ctx, f, f.tokens, f, raw, tokNow); ok {
			t.Errorf("%s: пустил", name)
		}
	}
}

func TestTokenRefusals(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	f.rows[1] = &fakeUser{name: OwnerUser, kind: KindOwner, author: DefaultOwnerAuthor, role: RoleAdmin}
	f.rows[2] = &fakeUser{name: "~b", author: "bot-beta", kind: KindAgent, role: RoleMember}
	f.rows[3] = &fakeUser{name: "~c", author: "bot-gamma", kind: KindAgent, role: RoleMember, disabled: true}
	_, err := IssueToken(ctx, f, f, 1, "x", "", tokNow)
	wantErr(t, err, i18n.ErrForbidden, "владельцу токен не выдаётся")
	_, err = IssueToken(ctx, f, f, 3, "x", "", tokNow)
	wantErr(t, err, i18n.ErrConflict, "отключённому — нет")
	_, err = IssueToken(ctx, f, f, 2, " ", "", tokNow)
	wantErr(t, err, i18n.ErrInvalid, "пустое имя")
	_, err = IssueToken(ctx, f, f, 2, "x", "2026-11-30", tokNow)
	wantErr(t, err, i18n.ErrInvalid, "срок в прошлом")
	_, err = IssueToken(ctx, f, f, 9, "x", "", tokNow)
	wantErr(t, err, i18n.ErrNotFound, "нет пользователя")

	exp, err := IssueToken(ctx, f, f, 2, "short", "2026-12-02", tokNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := TokenUser(ctx, f, f.tokens, f, exp.Secret, tokNow); !ok {
		t.Fatal("живой срок не пускает")
	}
	if _, ok := TokenUser(ctx, f, f.tokens, f, exp.Secret, tokNow.Add(48*time.Hour)); ok {
		t.Fatal("истёкший пускает")
	}
	live, _ := IssueToken(ctx, f, f, 2, "live", "", tokNow)
	wantErr(t, RevokeToken(ctx, f, 3, live.Token.ID, tokNow), i18n.ErrNotFound, "чужой токен не отозвать")
	if err := RevokeToken(ctx, f, 2, live.Token.ID, tokNow); err != nil {
		t.Fatal(err)
	}
	wantErr(t, RevokeToken(ctx, f, 2, live.Token.ID, tokNow), i18n.ErrNotFound, "повторный отзыв")
	if _, ok := TokenUser(ctx, f, f.tokens, f, live.Secret, tokNow); ok {
		t.Fatal("отозванный пускает")
	}
	other, _ := IssueToken(ctx, f, f, 2, "other", "", tokNow)
	f.rows[2].disabled = true
	if _, ok := TokenUser(ctx, f, f.tokens, f, other.Secret, tokNow); ok {
		t.Fatal("токен отключённого пускает")
	}
}

func TestEnsureAgentAndOwner(t *testing.T) {
	ctx := context.Background()
	f := newFakeUsers()
	if err := EnsureOwner(ctx, f, f); err != nil {
		t.Fatal(err)
	}
	if err := EnsureOwner(ctx, f, f); err != nil || len(f.rows) != 1 {
		t.Fatalf("владелец заведён дважды: %d %v", len(f.rows), err)
	}
	u, err := EnsureAgent(ctx, f, f, " bot-delta ")
	if err != nil || u.Kind != KindAgent || u.Author != "bot-delta" {
		t.Fatalf("агент: %+v %v", u, err)
	}
	if again, _ := EnsureAgent(ctx, f, f, "bot-delta"); again.ID != u.ID || len(f.rows) != 2 {
		t.Fatal("агент заведён дважды")
	}
	for _, alias := range []string{"owner", "Me", Owner()} {
		if o, err := EnsureAgent(ctx, f, f, alias); err != nil || o.Kind != KindOwner {
			t.Fatalf("%q стал агентом: %+v %v", alias, o, err)
		}
	}
	_, err = EnsureAgent(ctx, f, f, "")
	wantErr(t, err, i18n.ErrInvalid, "пустое имя")
	// Агент не входит паролем, даже если хэш ему кто-то задал.
	f.rows[u.ID].hash = "h:fake-pass-1234"
	if _, err := Authenticate(ctx, f, f, "~bot-delta", "fake-pass-1234"); err == nil {
		t.Fatal("агент вошёл паролем")
	}
}
