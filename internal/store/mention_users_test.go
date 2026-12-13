package store

import (
	"context"
	"testing"
)

// DOSKA-217: упоминание будит пользователя доски сразу, отключённого — нет.
func TestMentionWakesBoardUsers(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	id := Mk(t, s, "задача")
	if _, err := s.CreateUser(ctx, UserInput{Username: "newbie", Password: "long-enough-pw"}); err != nil {
		t.Fatal(err)
	}
	gone, err := s.CreateUser(ctx, UserInput{Username: "gone", Password: "long-enough-pw"})
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := s.UpdateUser(ctx, gone.ID, UserPatch{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Comment(ctx, id, "test", "@newbie @gone @stranger глянь"); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]int{"newbie": 1, "gone": 0, "stranger": 0} {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notifications WHERE who = ?`, who).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s: уведомлений %d, ждали %d", who, n, want)
		}
	}
}
