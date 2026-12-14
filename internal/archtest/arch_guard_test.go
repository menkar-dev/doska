package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// sqlCalls — методы database/sql, за которыми стоит запрос. Вызов без аргументов (r.URL.Query(),
// bufio.Scanner.Scan()) — не SQL: у запроса и у Scan аргументы есть всегда.
var sqlCalls = map[string]bool{
	"Query": true, "QueryContext": true, "QueryRow": true, "QueryRowContext": true,
	"Exec": true, "ExecContext": true, "Scan": true,
}

// registry — места вне internal/store, где ещё ходят в базу или сканируют строки: "файл:функция"
// (метод — Тип.Метод) от корня internal. Реестр только убывает: перенёс домен в репозиторий —
// удали его строки; новое место сюда не добавляют, а пишут в store. Точность — до функции: новый
// запрос внутри уже записанной функции сторож не заметит.
var registry = set(
	"jql/command.go:cmdQuery",
	"jql/command.go:loadCmdRefs",
	"jql/jql.go:jqlProject",
	"jql/jql_suggest.go:JQLSuggest",
	"jql/jql_suggest.go:countBy",
	"jql/jql_suggest.go:suggestStatuses",
	"jql/jql_suggest.go:suggestValues",
	"mcp/mcp.go:NewMCPServer",
	"view/dashboard.go:DashboardOf",
	"view/reports.go:FlowOf",
	"view/reports.go:ReleaseReport",
	"view/reports.go:VelocityOf",
	"view/roadmap.go:RoadmapOf",
	"view/status.go:Status",
	"view/status.go:statusSince",
	"web/handler.go:NewHandler",
	"web/ui.go:storeFuncsCtx",
)

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	switch ix := t.(type) {
	case *ast.IndexExpr:
		t = ix.X
	case *ast.IndexListExpr:
		t = ix.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// places — "файл:функция" всех мест с запросом или Scan в исходнике src.
func places(t *testing.T, name string, src any) map[string]bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			// var x = func() { db.Query(...) } на уровне пакета
			if g, ok := d.(*ast.GenDecl); ok {
				ast.Inspect(g, func(n ast.Node) bool {
					if isSQLCall(n) {
						out[name+":<пакет>"] = true
					}
					return true
				})
			}
			continue
		}
		if fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if isSQLCall(n) {
				out[name+":"+funcName(fn)] = true
			}
			return true
		})
	}
	return out
}

// isSQLCall — запрос/Scan или обращение к полю DB (так адаптер отдаёт базу хелперам store с Querier).
func isSQLCall(n ast.Node) bool {
	if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "DB" {
		return true
	}
	c, ok := n.(*ast.CallExpr)
	if !ok || len(c.Args) == 0 {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	return ok && sqlCalls[sel.Sel.Name]
}

// check возвращает сообщения о новых местах и об устаревших записях реестра.
func check(found, reg map[string]bool) []string {
	var out []string
	for p := range found {
		if !reg[p] {
			out = append(out, "новый доступ к БД вне internal/store: "+p+" — перенеси запрос в репозиторий store")
		}
	}
	for p := range reg {
		if !found[p] {
			out = append(out, "запись реестра больше не нужна: "+p+" — удали из реестра")
		}
	}
	sort.Strings(out)
	return out
}

func TestNoDBAccessOutsideStore(t *testing.T) {
	root := ".."
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "store" || rel == "archtest" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, "_kit.go") {
			return nil
		}
		for k := range places(t, rel, mustRead(t, p)) {
			found[k] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if msgs := check(found, registry); len(msgs) > 0 {
		t.Fatalf("сторож слоёв:\n%s", strings.Join(msgs, "\n"))
	}
}

const fixture = `package x

func Good() { _ = r.URL.Query(); s.Scan() }

func Bad(db *sql.DB) { db.QueryRowContext(ctx, "select 1").Scan(&v) }

type T struct{}

func (t *T) M(rows *sql.Rows) { rows.Scan(&a) }

func Pass(st *Store) { scanFor(st.DB, "x") }

var v = func() { db.Exec("x") }
`

func TestGuardSelf(t *testing.T) {
	got := places(t, "x/f.go", fixture)
	if len(got) != 4 || !got["x/f.go:Bad"] || !got["x/f.go:T.M"] || !got["x/f.go:Pass"] || !got["x/f.go:<пакет>"] {
		t.Fatalf("ловит не то: %v", got)
	}
	all := set("x/f.go:Bad", "x/f.go:T.M", "x/f.go:Pass", "x/f.go:<пакет>")
	if msgs := check(got, all); len(msgs) != 0 {
		t.Fatalf("лишние сообщения: %v", msgs)
	}
	if msgs := check(got, set("x/f.go:Bad", "x/f.go:Pass", "x/f.go:<пакет>")); len(msgs) != 1 || !strings.Contains(msgs[0], "новый") {
		t.Fatalf("новое место не поймано: %v", msgs)
	}
	all["x/f.go:Gone"] = true
	if msgs := check(got, all); len(msgs) != 1 || !strings.Contains(msgs[0], "удали из реестра") {
		t.Fatalf("устаревшая запись не поймана: %v", msgs)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
