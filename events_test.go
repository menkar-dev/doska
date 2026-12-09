package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// События пишутся ключом каталога: ev(...) принимает литерал ev.*/au.* и никаких фраз в аргументах;
// каждый ключ есть в en и ru, и каждый ev.*/au.* каталога где-то используется.
func TestEventWritersTakeCatalogKeys(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	used := map[string]bool{}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && (strings.HasPrefix(s, "ev.") || strings.HasPrefix(s, "au.")) && !strings.ContainsAny(s, " %") {
						used[s] = true
					}
				}
			case *ast.CallExpr:
				id, ok := x.Fun.(*ast.Ident)
				if !ok || id.Name != "ev" {
					return true
				}
				for i, a := range x.Args {
					lit, ok := a.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					s, _ := strconv.Unquote(lit.Value)
					switch {
					case i == 0 && !strings.HasPrefix(s, "ev.") && !strings.HasPrefix(s, "au."):
						t.Errorf("%s: ключ события %q без префикса ev./au.", fset.Position(x.Pos()), s)
					case i > 0 && (cyrillic.MatchString(s) || strings.Contains(s, " ")):
						t.Errorf("%s: фраза %q в аргументе события — нужен ключ каталога", fset.Position(x.Pos()), s)
					}
				}
			}
			return true
		})
	}
	delete(used, evJoinKey)
	delete(used, evJoinSemi)
	var bad []string
	for k := range used {
		for _, l := range langs {
			if _, ok := catalogs[l][k]; !ok {
				bad = append(bad, l+" "+k)
			}
		}
	}
	for k := range catalogs[langEN] {
		if (strings.HasPrefix(k, "ev.") || strings.HasPrefix(k, "au.")) && !used[k] {
			bad = append(bad, "не используется "+k)
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("ключи событий: %v", bad)
	}
}

func evCtx(lang string) context.Context { return withLang(context.Background(), lang) }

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
	s, err := openMem(t, 0)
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
	en, ru := logTexts(t, s, tk.ID, langEN), logTexts(t, s, tk.ID, langRU)
	if !strings.HasPrefix(en[0], "Created (Task), status: ") || !strings.HasPrefix(ru[0], "Создана (") {
		t.Fatalf("создание: %q / %q", en[0], ru[0])
	}
	if en[1] != "Summary: A → B (r)" || ru[1] != "Заголовок: A → B (r)" {
		t.Fatalf("правка: %q / %q", en[1], ru[1])
	}
	if _, err := s.db.Exec(`UPDATE workflow_statuses SET label = 'Переименован' WHERE key = ? AND workflow_id = ?`, tk.Status, tk.WorkflowID); err != nil {
		t.Fatal(err)
	}
	if got := logTexts(t, s, tk.ID, langEN)[0]; !strings.Contains(got, "status: Переименован") {
		t.Errorf("после переименования статуса: %q", got)
	}
}

// Записи прежнего формата (без ключа) показываются как записаны на любом языке; колонки key/args — NULL.
func TestLegacyEntriesRenderAsStored(t *testing.T) {
	s, err := openMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	tk, err := s.Create(ctx, NewTask{Title: "A", Author: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'event', 'old', 'Статус: Backlog → Done', '2999-01-01T00:00:00.000Z')`, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO audit(at, author, subject, text) VALUES ('2999-01-01T00:00:00.000Z', 'old', 'x', 'Спринт «S» заведён')`); err != nil {
		t.Fatal(err)
	}
	for _, l := range langs {
		texts := logTexts(t, s, tk.ID, l)
		if texts[len(texts)-1] != "Статус: Backlog → Done" {
			t.Errorf("%s: прежняя запись %q", l, texts[len(texts)-1])
		}
		au, err := s.Audit(evCtx(l), 5)
		if err != nil || au[0].Text != "Спринт «S» заведён" {
			t.Errorf("%s: аудит %v %v", l, au, err)
		}
	}
	a := buildActivity(mustDetail(t, s, tk.ID).Log, nil)
	last := a.Items[len(a.Items)-1]
	if last.Changes[0].Field != "State" || last.Changes[0].To != "Done" {
		t.Errorf("прежняя запись в ленте: %+v", last.Changes)
	}
}

// Аргументы событий переживают JSON: вложенные сообщения, статусы, типы, числа.
func TestEventArgsRoundTrip(t *testing.T) {
	in := ev("ev.chg", Fld("State"), St{WF: 3, Key: "k", Lab: "L"}, Typ("bug"), Paren{ev("ev.why_release", "1.0"), "r"})
	out, err := unmarshalArgs(marshalArgs(in.Args))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := msgText(langRU, in.Key, out), msgText(langRU, in.Key, in.Args); got != want {
		t.Errorf("%q != %q", got, want)
	}
	if n, _ := unmarshalArgs(`[5, 1.5]`); n[0] != 5 || n[1] != 1.5 {
		t.Errorf("числа: %v", n)
	}
}

// Миграция №29 повторно ничего не ломает и колонки на месте.
func TestEventColumnsMigrationIdempotent(t *testing.T) {
	skipPG(t, "user_version и файл — только SQLite")
	path := t.TempDir() + "/m.db"
	s, err := openFile(t, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 28`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = openFile(t, path, 0); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tb := range []string{"entries", "audit"} {
		var n int
		s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('` + tb + `') WHERE name IN ('key', 'args')`).Scan(&n)
		if n != 2 {
			t.Errorf("%s: колонок key/args %d", tb, n)
		}
	}
}

// Страница задачи и REST отдают одну историю на языке читателя: кука tb_lang в интерфейсе, Accept-Language с токеном.
func TestEventHistoryOverHTTPInBothLanguages(t *testing.T) {
	srv, st := browseEnv(t)
	ctx := context.Background()
	a := mk(t, st, "Ссылочная", inProject)
	b := mk(t, st, "Блокер", inProject)
	must(t, st.Link(ctx, a, "blocked_by", b, "test"))
	ck := login(t, srv)
	langCk := func(l string) reqOpt {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: langCookie, Value: l}) }
	}
	_, en := do(t, "GET", srv.URL+"/browse/INF-1", "", withCk(ck), langCk(langEN))
	_, ru := do(t, "GET", srv.URL+"/browse/INF-1", "", withCk(ck), langCk(langRU))
	if !strings.Contains(en, "Link added: blocked by INF-2") || strings.Contains(en, "Связь добавлена") {
		t.Errorf("страница en: нет английской истории")
	}
	if !strings.Contains(ru, "Связь добавлена: заблокирована задачей INF-2") || strings.Contains(ru, "Link added") {
		t.Errorf("страница ru: нет русской истории")
	}
	srvT, stT := newSecureServer(t)
	if _, err := stT.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := mk(t, stT, "x", inProject)
	must(t, stT.Link(ctx, id, "relates_to", mk(t, stT, "y", inProject), "test"))
	get := func(hdr map[string]string) string {
		out := callLang(t, srvT.URL, "GET", "/api/tasks/"+itoa(id), nil, map[string]string{"Authorization": "Bearer " + testToken, "Accept-Language": hdr["al"]}, 200)
		log := out["log"].([]any)
		return log[len(log)-1].(map[string]any)["text"].(string)
	}
	if got := get(map[string]string{}); !strings.HasPrefix(got, "Link added: related to ") {
		t.Errorf("REST по умолчанию: %q", got)
	}
	if got := get(map[string]string{"al": "ru"}); !strings.HasPrefix(got, "Связь добавлена: связана с ") {
		t.Errorf("REST ru: %q", got)
	}
}

// Аргументы не той формы и ключ, которого нет в каталоге, страницу не роняют: показывается сохранённый текст.
func TestEventBadArgsRenderAsStored(t *testing.T) {
	s, err := openMem(t, 0)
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
		if _, err := s.db.Exec(`INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', 'x', ?, ?, ?, ?)`,
			tk.ID, "stored "+r[0], at, r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range langs {
		texts := logTexts(t, s, tk.ID, l)
		got := strings.Join(texts[len(texts)-len(rows):], "|")
		if want := "stored ev.chg|stored ev.text_changed|stored ev.chg|stored ev.no_such_key"; got != want {
			t.Errorf("%s: %s", l, got)
		}
	}
	_ = buildActivity(mustDetail(t, s, tk.ID).Log, nil)
}
