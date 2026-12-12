package web

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// События пишутся ключом каталога: ev(...) принимает литерал ev.*/au.* и никаких фраз в аргументах;
// каждый ключ есть в en и ru, и каждый ev.*/au.* каталога где-то используется.
func TestEventWritersTakeCatalogKeys(t *testing.T) {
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
					case i > 0 && (i18n.Cyrillic.MatchString(s) || strings.Contains(s, " ")):
						t.Errorf("%s: фраза %q в аргументе события — нужен ключ каталога", fset.Position(x.Pos()), s)
					}
				}
			}
			return true
		})
	}
	delete(used, i18n.EvJoinKey)
	delete(used, i18n.EvJoinSemi)
	var bad []string
	for k := range used {
		for _, l := range i18n.Langs {
			if _, ok := i18n.Catalogs[l][k]; !ok {
				bad = append(bad, l+" "+k)
			}
		}
	}
	for k := range i18n.Catalogs[i18n.LangEN] {
		if (strings.HasPrefix(k, "ev.") || strings.HasPrefix(k, "au.")) && !used[k] {
			bad = append(bad, "не используется "+k)
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("ключи событий: %v", bad)
	}
}

// Страница задачи и REST отдают одну историю на языке читателя: кука tb_lang в интерфейсе, Accept-Language с токеном.
func TestEventHistoryOverHTTPInBothLanguages(t *testing.T) {
	srv, st := browseEnv(t)
	ctx := context.Background()
	a := store.Mk(t, st, "Ссылочная", inProject)
	b := store.Mk(t, st, "Блокер", inProject)
	store.Must(t, st.Link(ctx, a, "blocked_by", b, "test"))
	ck := login(t, srv)
	langCk := func(l string) reqOpt {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: langCookie, Value: l}) }
	}
	_, en := do(t, "GET", srv.URL+"/browse/INF-1", "", withCk(ck), langCk(i18n.LangEN))
	_, ru := do(t, "GET", srv.URL+"/browse/INF-1", "", withCk(ck), langCk(i18n.LangRU))
	if !strings.Contains(en, "Link added: blocked by INF-2") || strings.Contains(en, "Связь добавлена") {
		t.Errorf("страница en: нет английской истории")
	}
	if !strings.Contains(ru, "Связь добавлена: заблокирована задачей INF-2") || strings.Contains(ru, "Link added") {
		t.Errorf("страница ru: нет русской истории")
	}
	srvT, stT := newSecureServer(t)
	if _, err := stT.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := store.Mk(t, stT, "x", inProject)
	store.Must(t, stT.Link(ctx, id, "relates_to", store.Mk(t, stT, "y", inProject), "test"))
	get := func(hdr map[string]string) string {
		out := callLang(t, srvT.URL, "GET", "/api/tasks/"+store.Itoa(id), nil, map[string]string{"Authorization": "Bearer " + testToken, "Accept-Language": hdr["al"]}, 200)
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
