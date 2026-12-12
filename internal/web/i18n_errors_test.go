package web

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// keyArg — какой по счёту аргумент конструктора ошибки несёт ключ каталога.
var keyArg = map[string]int{"invalid": 0, "notFound": 0, "forbidden": 0, "conflict": 0, "jqlErr": 1,
	"cmdError": 3, "confirmErr": 2, "writeKey": 3, "msgText": 1, "Key": 0}

// Ошибка собирается из ключа каталога: литерал-сообщение в конструкторе — провал; каждый
// err.* из кода есть в en и ru, и каждый err.* каталога где-то используется.
func TestErrorConstructorsTakeCatalogKeys(t *testing.T) {
	files := goSources()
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
		where := func(n ast.Node) string { return fset.Position(n.Pos()).String() }
		normalizeQualified(file)
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && strings.HasPrefix(s, "err.") && !strings.ContainsAny(s, " %") {
						used[s] = true
					}
				}
			case *ast.CompositeLit:
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "K" && f != "../i18n/errs.go" && f != "../store/events.go" {
					t.Errorf("%s: K{…} в обход Key(\"err.…\")", where(x))
				}
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "MsgError" {
					for _, e := range x.Elts {
						kv, ok := e.(*ast.KeyValueExpr)
						if !ok || kv.Key.(*ast.Ident).Name != "Key" {
							continue
						}
						if lit, ok := kv.Value.(*ast.BasicLit); !ok || !strings.HasPrefix(lit.Value, `"err.`) {
							if f != "../i18n/errs.go" && f != "../jql/jql.go" {
								t.Errorf("%s: MsgError без ключа err.*", where(kv))
							}
						}
					}
				}
			case *ast.CallExpr:
				switch fn := x.Fun.(type) {
				case *ast.Ident:
					i, ok := keyArg[fn.Name]
					if !ok || f == "../i18n/errs.go" || len(x.Args) <= i {
						return true
					}
					lit, isLit := x.Args[i].(*ast.BasicLit)
					if !isLit {
						if fn.Name != "msgText" && fn.Name != "jqlErr" {
							t.Errorf("%s: %s: ключ не литерал", where(x), fn.Name)
						}
						return true
					}
					if s, _ := strconv.Unquote(lit.Value); !strings.HasPrefix(s, "err.") && !(fn.Name == "Key" && (strings.HasPrefix(s, "ev.") || strings.HasPrefix(s, "au."))) {
						t.Errorf("%s: %s(%s): сообщение литералом, нужен ключ err.*", where(x), fn.Name, lit.Value)
					}
				case *ast.SelectorExpr:
					// fmt.Errorf("%w: текст", ErrX) — тот же литерал в обход конструктора.
					if id, ok := fn.X.(*ast.Ident); ok && id.Name == "fmt" && fn.Sel.Name == "Errorf" {
						for _, a := range x.Args {
							if id, ok := a.(*ast.Ident); ok && (id.Name == "ErrInvalid" || id.Name == "ErrNotFound" ||
								id.Name == "ErrConflict" || id.Name == "ErrForbidden") {
								t.Errorf("%s: fmt.Errorf оборачивает %s: нужен конструктор с ключом", where(x), id.Name)
							}
						}
					}
				}
			}
			return true
		})
	}
	var orphan, missing []string
	for k := range used {
		for _, l := range i18n.Langs {
			if _, ok := i18n.Catalogs[l][k]; !ok {
				missing = append(missing, l+" "+k)
			}
		}
	}
	for k := range i18n.Catalogs[i18n.LangEN] {
		if strings.HasPrefix(k, "err.") && !used[k] {
			orphan = append(orphan, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(orphan)
	if len(missing) > 0 {
		t.Errorf("ключей нет в каталоге: %v", missing)
	}
	if len(orphan) > 0 {
		t.Errorf("ключи err.* каталога без использования: %v", orphan)
	}
}

// normalizeQualified сводит i18n.Invalid(…), i18n.K{…}, i18n.ErrInvalid к тем именам, что искал тест до
// разбиения на пакеты: правило то же, а вызовы живут и в store, и в i18n.
func normalizeQualified(file *ast.File) {
	own := func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && (id.Name == "i18n" || id.Name == "store" || id.Name == "workflow")
	}
	bare := func(e ast.Expr, lower bool) ast.Expr {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || !own(sel.X) {
			if id, ok := e.(*ast.Ident); ok && lower && id.Name != "Key" && id.Name != "" && id.Name[0] >= 'A' && id.Name[0] <= 'Z' {
				return ast.NewIdent(strings.ToLower(id.Name[:1]) + id.Name[1:])
			}
			return e
		}
		n := sel.Sel.Name
		if lower && n != "Key" {
			n = strings.ToLower(n[:1]) + n[1:]
		}
		return ast.NewIdent(n)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			x.Fun = bare(x.Fun, true)
			for i, a := range x.Args {
				if sel, ok := a.(*ast.SelectorExpr); ok && own(sel.X) && strings.HasPrefix(sel.Sel.Name, "Err") {
					x.Args[i] = bare(a, false)
				}
			}
		case *ast.CompositeLit:
			if x.Type != nil {
				x.Type = bare(x.Type, false)
			}
		}
		return true
	})
}

func callLang(t *testing.T, base, method, path string, body any, hdr map[string]string, wantCode int) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, base+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantCode {
		t.Fatalf("%s %s: %d, ждали %d: %s", method, path, resp.StatusCode, wantCode, raw)
	}
	var out map[string]any
	json.Unmarshal(raw, &out)
	return out
}

// Один и тот же неверный запрос: en по умолчанию, ru по Accept-Language только у запроса с токеном,
// кука важнее заголовка; без токена (интерфейс) заголовок не слушаем — язык как у страниц; code — ключ.
func TestRESTErrorLanguage(t *testing.T) {
	srv, _ := newSecureServer(t)
	tok := map[string]string{"Authorization": "Bearer " + testToken}
	with := func(extra map[string]string) map[string]string {
		h := map[string]string{}
		for k, v := range tok {
			h[k] = v
		}
		for k, v := range extra {
			h[k] = v
		}
		return h
	}
	bad := map[string]any{"title": " ", "author": "claude-t"}
	en := callLang(t, srv.URL, "POST", "/api/tasks", bad, tok, 400)
	ru := callLang(t, srv.URL, "POST", "/api/tasks", bad, with(map[string]string{"Accept-Language": "ru-RU,ru;q=0.9,en;q=0.8"}), 400)
	ck := callLang(t, srv.URL, "POST", "/api/tasks", bad, with(map[string]string{"Accept-Language": "ru", "Cookie": "tb_lang=en"}), 400)
	if en["error"] != "invalid request: empty title" || en["code"] != "err.task.empty_title" {
		t.Errorf("en: %v", en)
	}
	if ru["error"] != "неверный запрос: пустой заголовок" || ru["code"] != "err.task.empty_title" {
		t.Errorf("ru: %v", ru)
	}
	if ck["error"] != en["error"] {
		t.Errorf("кука tb_lang=en должна перебить Accept-Language: ru, получили %v", ck["error"])
	}
	nf := callLang(t, srv.URL, "GET", "/api/tasks/9999", nil, with(map[string]string{"Accept-Language": "ru"}), 404)
	if nf["code"] != "err.nf.issue_id" || !strings.HasPrefix(nf["error"].(string), "не найдено: ") {
		t.Errorf("404 ru: %v", nf)
	}
	// Интерфейс без токена: Accept-Language браузера не меняет язык, кука — меняет.
	open := newTestServer(t)
	ui := callLang(t, open.URL, "POST", "/api/tasks", bad, map[string]string{"Accept-Language": "ru"}, 400)
	if ui["error"] != en["error"] {
		t.Errorf("без токена Accept-Language не должен менять язык: %v", ui["error"])
	}
	uiRu := callLang(t, open.URL, "POST", "/api/tasks", bad, map[string]string{"Accept-Language": "en", "Cookie": "tb_lang=ru"}, 400)
	if uiRu["error"] != ru["error"] {
		t.Errorf("кука tb_lang=ru: %v", uiRu["error"])
	}
}

// Пакетная правка: тексты отказов по задачам и сводка — на языке запроса; конфликт остаётся 409 со structured-полями.
func TestBulkFailuresLocalized(t *testing.T) {
	srv, st := newSecureServer(t)
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	tok := map[string]string{"Authorization": "Bearer " + testToken}
	callLang(t, srv.URL, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "author": "claude-t"}, tok, 201)
	out := callLang(t, srv.URL, "POST", "/api/tasks/bulk", map[string]any{"ids": []int{1, 9999}, "priority": "P1", "author": "claude-t"},
		map[string]string{"Accept-Language": "ru", "Authorization": "Bearer " + testToken}, 400)
	fails, _ := out["failures"].([]any)
	if len(fails) != 1 {
		t.Fatalf("failures: %v", out)
	}
	f := fails[0].(map[string]any)
	if f["code"] != "err.nf.issue_id" || !strings.HasPrefix(f["error"].(string), "не найдено: задача #9999") {
		t.Errorf("отказ задачи: %v", f)
	}
	if !strings.HasPrefix(out["error"].(string), "ничего не изменено, не прошли: #9999: не найдено") || out["code"] != "err.bulk.failed" {
		t.Errorf("сводка: %v", out)
	}
}

// MCP: ошибка инструмента по-английски, с lang=ru — по-русски; схема инструмента принимает lang.
func TestMCPErrorLang(t *testing.T) {
	srv := newTestServer(t)
	args := map[string]any{"author": "claude-t", "title": " ", "project": "infra"}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": args}))
	if !isErr || !strings.Contains(txt, "empty title") {
		t.Fatalf("en: %s", txt)
	}
	args["lang"] = "ru"
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": args}))
	if !isErr || !strings.Contains(txt, "пустой заголовок") {
		t.Fatalf("ru: %s", txt)
	}
}

// Каждая английская подсказка подсказок JQL и палитры, написанная литералом, есть в каталоге hint.*.
func TestSuggestHintsHaveCatalogEntries(t *testing.T) {
	q := `"((?:[^"\\]|\\.)*)"`
	pats := []string{`[Hh]int:\s*` + q, `\bfn\("[^"]*",\s*` + q + `\)`, `staticVal\("[^"]*",\s*"[^"]*",\s*` + q,
		`opDef\{"[^"]*",\s*"[^"]*",\s*` + q + `\}`, `it\.Hint = ` + q, `\{"-\d+d",\s*` + q + `\}`}
	for _, f := range []string{"../jql/jql_suggest.go", "../jql/command.go", "../jql/command_suggest.go", "../jql/fields.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pats {
			for _, m := range regexp.MustCompile(p).FindAllStringSubmatch(string(b), -1) {
				h := strings.ReplaceAll(m[1], `\"`, `"`)
				if strings.HasPrefix(h, "bulk.") {
					continue
				}
				if _, ok := jql.HintKeys[h]; !ok {
					t.Errorf("%s: подсказки %q нет в каталоге hint.*", f, h)
				}
			}
		}
	}
}

// Подсказки и ошибка разбора в ответе подсказки идут на языке запроса.
func TestSuggestLanguage(t *testing.T) {
	srv, _ := newSecureServer(t)
	get := func(lang string) map[string]any {
		return callLang(t, srv.URL, "GET", "/api/jql/suggest?q=project+%3D+x+", nil,
			map[string]string{"Authorization": "Bearer " + testToken, "Accept-Language": lang}, 200)
	}
	hints := func(m map[string]any) string {
		var out []string
		for _, it := range m["items"].([]any) {
			h, _ := it.(map[string]any)["hint"].(string)
			out = append(out, h)
		}
		return strings.Join(out, "|")
	}
	if h := hints(get("en")); !strings.Contains(h, "Sort the result") {
		t.Errorf("en: %s", h)
	}
	if h := hints(get("ru")); !strings.Contains(h, "Сортировка результата") || strings.Contains(h, "Sort the result") {
		t.Errorf("ru: %s", h)
	}
	s := &jql.Suggestion{Items: []jql.SuggestItem{
		{Category: "project", Hint: "Release (archived)", Named: true},
		{Category: "active", Hint: "Sprint", Named: true},
		{Kind: "create", Category: "label", Text: "+ create label «ux»", Insert: "ux ", Hint: "send create_labels=true"},
	}}
	s.Localize(i18n.LangRU)
	if got := s.Items[0].Hint; got != "Release (в архиве)" {
		t.Errorf("archived: %q", got)
	}
	if got := s.Items[1].Hint; got != "Sprint" {
		t.Errorf("имя процесса переведено: %q", got)
	}
	if got := s.Items[2].Text; got != "+ создать метку «ux»" {
		t.Errorf("create label: %q", got)
	}
}
