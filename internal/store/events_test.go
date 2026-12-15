package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

func evCtx(lang string) context.Context { return i18n.WithLang(context.Background(), lang) }

func logTexts(t *testing.T, s *Store, id int64, lang string) []string {
	t.Helper()
	d, err := s.Detail(evCtx(lang), id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range d.Log {
		out = append(out, e.Text)
	}
	return out
}

// История одной задачи читается на языке читателя; переименованный статус виден в уже записанных событиях.
func TestEventHistoryLanguageAndStatusRename(t *testing.T) {
	s, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	tk, err := s.Create(ctx, NewTask{Title: "A", Author: "t"})
	if err != nil {
		t.Fatal(err)
	}
	title := "B"
	if _, err := s.Update(ctx, tk.ID, Patch{Title: &title, Author: "t", Reason: "r"}); err != nil {
		t.Fatal(err)
	}
	en, ru := logTexts(t, s, tk.ID, i18n.LangEN), logTexts(t, s, tk.ID, i18n.LangRU)
	if !strings.HasPrefix(en[0], "Created (Task), status: ") || !strings.HasPrefix(ru[0], "Создана (") {
		t.Fatalf("создание: %q / %q", en[0], ru[0])
	}
	if en[1] != "Summary: A → B (r)" || ru[1] != "Заголовок: A → B (r)" {
		t.Fatalf("правка: %q / %q", en[1], ru[1])
	}
	if _, err := s.DB.Exec(`UPDATE workflow_statuses SET label = 'Переименован' WHERE key = ? AND workflow_id = ?`, tk.Status, tk.WorkflowID); err != nil {
		t.Fatal(err)
	}
	if got := logTexts(t, s, tk.ID, i18n.LangEN)[0]; !strings.Contains(got, "status: Переименован") {
		t.Errorf("после переименования статуса: %q", got)
	}
}

// Записи прежнего формата (без ключа) показываются как записаны на любом языке; колонки key/args — NULL.
func TestLegacyEntriesRenderAsStored(t *testing.T) {
	s, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	tk, err := s.Create(ctx, NewTask{Title: "A", Author: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', 'old', 'Статус: Backlog → Done', '2999-01-01T00:00:00.000Z')`, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO audit(at, author, subject, text) VALUES ('2999-01-01T00:00:00.000Z', 'old', 'x', 'Спринт «S» заведён')`); err != nil {
		t.Fatal(err)
	}
	for _, l := range i18n.Langs {
		texts := logTexts(t, s, tk.ID, l)
		if texts[len(texts)-1] != "Статус: Backlog → Done" {
			t.Errorf("%s: прежняя запись %q", l, texts[len(texts)-1])
		}
		au, err := s.Audit(evCtx(l), 5)
		if err != nil || au[0].Text != "Спринт «S» заведён" {
			t.Errorf("%s: аудит %v %v", l, au, err)
		}
	}
	a := BuildActivity(mustDetail(t, s, tk.ID).Log, nil)
	last := a.Items[len(a.Items)-1]
	if last.Changes[0].Field != "State" || last.Changes[0].To != "Done" {
		t.Errorf("прежняя запись в ленте: %+v", last.Changes)
	}
}

// Аргументы событий переживают JSON: вложенные сообщения, статусы, типы, числа.
func TestEventArgsRoundTrip(t *testing.T) {
	in := ev("ev.chg", Fld("State"), St{WF: 3, Key: "k", Lab: "L"}, Typ("bug"), Paren{ev("ev.why_release", "1.0"), "r"})
	s, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out, err := unmarshalArgs(marshalArgs(context.Background(), s.DB, in.Args))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := i18n.MsgText(i18n.LangRU, in.Key, out), i18n.MsgText(i18n.LangRU, in.Key, in.Args); got != want {
		t.Errorf("%q != %q", got, want)
	}
	if n, _ := unmarshalArgs(`[5, 1.5]`); n[0] != 5 || n[1] != 1.5 {
		t.Errorf("числа: %v", n)
	}
}

// Миграция №29 повторно ничего не ломает и колонки на месте.
func TestEventColumnsMigrationIdempotent(t *testing.T) {
	SkipPG(t, "user_version и файл — только SQLite")
	path := t.TempDir() + "/m.db"
	s, err := OpenFile(t, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`PRAGMA user_version = 28`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = OpenFile(t, path, 0); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tb := range []string{"entries", "audit"} {
		var n int
		s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('` + tb + `') WHERE name IN ('key', 'args')`).Scan(&n)
		if n != 2 {
			t.Errorf("%s: колонок key/args %d", tb, n)
		}
	}
}

// Аргументы не той формы и ключ, которого нет в каталоге, страницу не роняют: показывается сохранённый текст.
func TestEventBadArgsRenderAsStored(t *testing.T) {
	s, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tk, err := s.Create(context.Background(), NewTask{Title: "A", Author: "t"})
	if err != nil {
		t.Fatal(err)
	}
	rows := [][2]string{
		{"ev.chg", `[]`},
		{"ev.text_changed", `[{"$":"f","v":"Title"}]`},
		{"ev.chg", `[{"$":"d","v":"x"},{"$":"s","wf":true}]`},
		{"ev.no_such_key", `[]`},
	}
	for i, r := range rows {
		at := fmt.Sprintf("2999-01-01T00:00:0%d.000Z", i)
		if _, err := s.DB.Exec(`INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', 'x', ?, ?, ?, ?)`,
			tk.ID, "stored "+r[0], at, r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range i18n.Langs {
		texts := logTexts(t, s, tk.ID, l)
		got := strings.Join(texts[len(texts)-len(rows):], "|")
		if want := "stored ev.chg|stored ev.text_changed|stored ev.chg|stored ev.no_such_key"; got != want {
			t.Errorf("%s: %s", l, got)
		}
	}
	_ = BuildActivity(mustDetail(t, s, tk.ID).Log, nil)
}

func ev(key string, a ...any) i18n.M { return issue.Ev(key, a...) }
