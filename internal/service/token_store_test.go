package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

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
	if _, err := svc.Tokens().IssueFor(ctx, "owner", "cli"); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("владельцу из -token-for: %v", err)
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
