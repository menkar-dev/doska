package store

import (
	"context"
	"strings"
	"testing"
)

func TestEventWritesStatusID(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	defer s.Close()
	ctx := context.Background()
	tk, err := s.Create(ctx, NewTask{Title: "A", Author: "t"})
	Must(t, err)
	st := "in_progress"
	_, err = s.Update(ctx, tk.ID, Patch{Status: &st, Author: "t"})
	Must(t, err)
	var args string
	Must(t, s.DB.QueryRow(`SELECT args FROM entries WHERE task_id = ? AND key = 'ev.chg' ORDER BY id DESC LIMIT 1`, tk.ID).Scan(&args))
	if want := taskStatusID(t, s, tk.ID); !strings.Contains(args, `"id":`+Itoa(want)) {
		t.Errorf("статус записан не номером: %s (ждали id %d)", args, want)
	}
}
