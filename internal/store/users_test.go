package store

import (
	"context"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func init() { bcryptCost = bcrypt.MinCost }

func TestUserStoreRules(t *testing.T) {
	st, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, err := st.CreateUser(ctx, UserInput{Username: "Alice", Password: "short"}); err == nil {
		t.Error("короткий пароль принят")
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: "bad name", Password: "long-enough-pw"}); err == nil {
		t.Error("логин с пробелом принят")
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: "x", Password: "long-enough-pw"}); err == nil {
		t.Error("логин из одной буквы принят")
	}
	a, err := st.CreateUser(ctx, UserInput{Username: "Alice", Name: "Alice A", Password: "long-enough-pw"})
	if err != nil || a.Username != "alice" || a.Role != roleMember || !a.HasPassword {
		t.Fatalf("создан %+v, %v", a, err)
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: "ALICE", Password: "long-enough-pw"}); err == nil {
		t.Error("дубль логина без учёта регистра принят")
	}
	if _, err := st.Authenticate(ctx, "alice", "wrong-password"); err == nil {
		t.Error("неверный пароль принят")
	}
	if u, err := st.Authenticate(ctx, " ALICE ", "long-enough-pw"); err != nil || u.ID != a.ID {
		t.Errorf("вход: %v", err)
	}
	// owner без пароля войти паролем не может.
	if _, err := st.Authenticate(ctx, OwnerUser, ""); err == nil {
		t.Error("вход в owner без пароля")
	}
	// Единственного администратора нельзя ни отключить, ни понизить.
	o, _ := st.UserByName(ctx, OwnerUser)
	yes, member := true, roleMember
	if _, err := st.UpdateUser(ctx, o.ID, UserPatch{Disabled: &yes}); err == nil {
		t.Error("последний администратор отключён")
	}
	if _, err := st.UpdateUser(ctx, o.ID, UserPatch{Role: &member}); err == nil {
		t.Error("последний администратор понижен")
	}
	if _, err := st.UpdateUser(ctx, a.ID, UserPatch{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate(ctx, "alice", "long-enough-pw"); err == nil {
		t.Error("отключённый вошёл")
	}
	// Пароль owner из окружения ставится один раз.
	if set, err := st.SeedOwnerPassword(ctx, "env-password-1"); err != nil || !set {
		t.Fatalf("seed: %v %v", set, err)
	}
	if set, _ := st.SeedOwnerPassword(ctx, "env-password-2"); set {
		t.Error("пароль из окружения затёр существующий")
	}
	if _, err := st.Authenticate(ctx, OwnerUser, "env-password-1"); err != nil {
		t.Errorf("owner не входит: %v", err)
	}
}
