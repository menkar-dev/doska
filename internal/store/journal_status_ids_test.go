package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

type journalRow struct{ key, args, text string }

func journalTexts(t *testing.T, db Querier, table string, lang string) []string {
	t.Helper()
	ctx := i18n.WithLang(context.Background(), lang)
	r := newRenderer(ctx, db)
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(key, ''), COALESCE(args, ''), text FROM `+table+` WHERE key IS NOT NULL ORDER BY id`)
	Must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var x journalRow
		Must(t, rows.Scan(&x.key, &x.args, &x.text))
		out = append(out, r.text(x.key, x.args, x.text))
	}
	return out
}

func journalArgs(t *testing.T, db *sql.DB, table string, id int64) string {
	t.Helper()
	var a string
	Must(t, db.QueryRow(`SELECT args FROM `+table+` WHERE id = ?`, id).Scan(&a))
	return a
}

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
	if want := taskStatusID(t, s, tk.ID); !strings.Contains(args, `"id":`+itoa(want)) {
		t.Errorf("статус записан не номером: %s (ждали id %d)", args, want)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
