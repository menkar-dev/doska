package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Новый агент из -token-for — без ролей, как из интерфейса; у заведённого роли остаются (DOSKA-269).
func TestTokenForNewAgentHasNoRoles(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "demo", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	can := func(it *IssuedTokenDTO) bool {
		u, ok := svc.Tokens().Authenticate(ctx, it.Token)
		if !ok {
			t.Fatal("токен не принят")
		}
		return svc.Permissions().Can(ctx, u.ID, PermBrowse, "demo")
	}
	for _, created := range []bool{true, false} { // повторная выдача ролей тоже не даёт
		it, err := svc.Tokens().IssueFor(ctx, "bot-new", "cli")
		if err != nil {
			t.Fatal(err)
		}
		if can(it) {
			t.Fatal("новый агент из -token-for видит проект без роли")
		}
		if it.NewAgent != created {
			t.Fatalf("заведён ли агент: %v, ждали %v", it.NewAgent, created)
		}
	}
	// Агент, заведённый записью по общему токену, — Developer, и выдача токена этого не меняет.
	if err := svc.Users().EnsureAgent(ctx, "Bot-Old"); err != nil {
		t.Fatal(err)
	}
	it, err := svc.Tokens().IssueFor(ctx, "Bot-Old", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if !can(it) || it.NewAgent {
		t.Fatalf("роли заведённого агента пропали: %+v", it)
	}
}

// Токены на настоящей базе: выдача при запуске заводит агента, учёт общего токена копится и пишется в базу,
// чужие токены — только администратору. Имена выдуманные.
func TestTokenServiceOnStore(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	svc := New(st)
	it, err := svc.Tokens().IssueFor(ctx, "bot-eta", "cli")
	if err != nil {
		t.Fatal(err)
	}
	u, ok := svc.Tokens().Authenticate(ctx, it.Token)
	if !ok || u.Author != "bot-eta" || u.Kind != KindAgent {
		t.Fatalf("токен из -token-for: %+v %v", u, ok)
	}
	for _, name := range []string{"owner", "владелец"} {
		if _, err := svc.Tokens().IssueFor(ctx, name, "cli"); !errors.Is(err, i18n.ErrForbidden) {
			t.Fatalf("%s из -token-for: %v", name, err)
		}
	}

	tk := svc.Tokens()
	tk.CountLegacy("bot-theta")
	tk.CountLegacy("bot-theta")
	tk.CountLegacy("")
	for i := range legacyMaxKeys + 5 {
		tk.CountLegacy(fmt.Sprintf("bot-%d", i))
	}
	if n := len(tk.legacy); n != legacyMaxKeys+1 {
		t.Fatalf("ключей учёта в памяти: %d", n)
	}
	if err := tk.FlushLegacy(ctx); err != nil {
		t.Fatal(err)
	}
	tk.CountLegacy("bot-theta")
	us, err := tk.LegacyUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, x := range us {
		got[x.Author] = x.Requests
	}
	if got["bot-theta"] != 3 || got[""] != 1 || got[legacyOther] == 0 {
		t.Fatalf("учёт общего токена: %v", got)
	}

	// Участник не видит чужие токены и учёт.
	member := WithPrincipal(ctx, &Principal{UserID: 99, Name: "dana", Roles: map[string]string{}})
	if _, err := tk.List(member, u.ID); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("чужие токены участнику: %v", err)
	}
	if _, err := tk.LegacyUsage(member); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("учёт участнику: %v", err)
	}
}
