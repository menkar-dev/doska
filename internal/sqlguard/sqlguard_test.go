// Пакет сторожит склейку SQL: тест разбирает исходники модуля и проверяет аргумент-запрос каждого вызова.
package sqlguard

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const modPath = "github.com/menkar-dev/doska"

// exceptions — реестр неконстантных запросов: «файл:функция» → почему значение клиента в них попасть не может.
// Новая склейка сюда не добавляется «чтобы прошло»: значение клиента идёт плейсхолдером `?`.
type exception struct {
	n   int
	why string
}

var exceptions = map[string]exception{
	"internal/jql/command.go:cmdQuery": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/jql/command.go:loadCmdRefs": {4, "VisLit/AndVis*: ключи проектов только слаги по slugRe, значения клиента — плейсхолдеры; ByteOrder — литерал диалекта"},
	"internal/jql/jql.go:anyOf": {1, "conds — условия компилятора JQL: колонки из словаря, значения `?`"},
	"internal/jql/jql.go:listOf": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (вызывающие передают литералы)"},
	"internal/jql/jql_suggest.go:countBy": {1, "query — литерал плюс vis от VisSQL/VisLit"},
	"internal/jql/jql_suggest.go:suggestStatuses": {1, "where — список `?` по числу значений, значения аргументами"},
	"internal/jql/jql_suggest.go:suggestValues": {7, "VisLit/AndVis*: ключи проектов только слаги по slugRe, значения клиента — плейсхолдеры; ByteOrder/ConcatDistinct — литералы диалекта"},
	"internal/store/access.go:VisLit": {1, "ключ проекта вписан литералом только после slugRe (кавычка невозможна)"},
	"internal/store/access.go:taskVia": {1, "table — литерал из этого файла"},
	"internal/store/attachments.go:scanAttachments": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/backend_pg_kit.go:PgTemplate": {1, "[pg] тестовый набор: имя базы генерируется PgRandName"},
	"internal/store/backend_pg_kit.go:openMemSeeded": {3, "[pg] тестовый набор: имя базы генерируется PgRandName"},
	"internal/store/backup.go:vacuumSnapshot": {1, "VACUUM INTO не принимает параметр; путь из конфигурации и констант, sqlQuote удваивает кавычки"},
	"internal/store/comments.go:Activity": {4, "cond — литералы с `?` и VisSQL, op/order — выбор из двух литералов, LIMIT — int"},
	"internal/store/dialect.go:InsertID": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест: добавляет литерал RETURNING id"},
	"internal/store/filters.go:scanFilters": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/notify.go:MarkRead": {2, "число плейсхолдеров `?` по длине списка"},
	"internal/store/notify.go:Notifications": {4, "литералы с `?`, VisSQL, op/order — выбор из двух литералов"},
	"internal/store/notify.go:Unread": {2, "литералы с `?` и VisSQL"},
	"internal/store/pgdriver.go:ExecContext": {2, "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:Prepare": {1, "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:PrepareContext": {1, "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:Query": {1, "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:QueryContext": {2, "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgstore.go:MigratePG": {1, "текст миграции из embed, не от клиента"},
	"internal/store/review2_kit.go:MustExec": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (тестовый набор)"},
	"internal/store/schema.go:addEventColumns": {1, "table/col — литералы из двух списков в этой же функции"},
	"internal/store/schema.go:applyMigration": {2, "текст миграции из кода; user_version — int"},
	"internal/store/schema.go:dropBlockedStatus": {1, "order — один из двух литералов"},
	"internal/store/schema.go:mergeSprints": {2, "миграция: операторы — литералы цикла"},
	"internal/store/schema.go:preflight": {1, "миграция: операторы — литералы"},
	"internal/store/sprint_history.go:histMembers": {1, "where — литерал с `?`, AndTaskVis — слаги VisLit"},
	"internal/store/sprint_tails_migration.go:exec": {2, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/sprint_tails_migration.go:rows": {2, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/sprints.go:ScanSprintsFor": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест; sprintColsFor/sprintOrder — литералы"},
	"internal/store/sprints.go:SprintRef": {1, "q — литерал, выбранный по виду ссылки; значения аргументами"},
	"internal/store/sprints.go:Sprints": {1, "where — литералы"},
	"internal/store/sprints.go:scanSprints": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/standard_workflow.go:applyStandardWorkflow": {1, "d.nowExpr — литерал диалекта"},
	"internal/store/standard_workflow.go:column": {2, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/standard_workflow.go:exec": {2, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/store.go:Assignees": {1, "AndVis — слаги VisLit, ByteOrder — литерал диалекта"},
	"internal/store/store.go:List": {9, "where — литералы с `?`, VisSQL, jq.Where/jq.Order из компилятора JQL (колонки из словаря, значения `?`), col — литералы вызовов in(), ORDER BY из словаря, LIMIT — int"},
	"internal/store/store.go:strings": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/types.go:intList": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/versions.go:AllVersions": {2, "where — литералы, VisSQL (плейсхолдеры)"},
	"internal/store/versions.go:StringList": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/versions.go:Versions": {1, "where — литералы, VisSQL (плейсхолдеры)"},
	"internal/store/versions.go:scanVersions": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/workflow.go:AuditPage": {1, "op/order — выбор из двух литералов"},
	"internal/store/workflow.go:Projects": {1, "q — литералы и VisSQL"},
	"internal/store/workflow.go:applyMoves": {1, "where — литерал вызывающего (st.workflow_id = ? / t.project = ?)"},
	"internal/store/workflow.go:archivedReopen": {1, "число плейсхолдеров `?` по длине списка"},
	"internal/store/workflow.go:pickPrefix": {1, "запросы — литералы из таблицы в функции"},
	"internal/store/workflow.go:refsTx": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/workflow.go:writeStatuses": {1, "число плейсхолдеров `?` по длине списка"},
	"internal/store/worklog.go:scanWorklogs": {1, "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/view/dashboard.go:DashboardOf": {2, "FlowCatSQL/OpenBlockerSQL — константы, vis — VisSQL (плейсхолдеры)"},
	"internal/view/reports.go:FlowOf": {1, "col — tasks/points, proj — константа или VisSQL"},
	"internal/view/roadmap.go:RoadmapOf": {1, "число плейсхолдеров `?` по длине списка, AndVis — слаги"},
	"internal/view/status.go:statusSince": {1, "число плейсхолдеров `?` по длине списка"},
}

var sqlCalls = map[string]bool{"Query": true, "QueryRow": true, "Exec": true, "Prepare": true}

// sqlHelpers — обёртки модуля, которым запрос или кусок условия приходит аргументом: имя → номер аргумента.
var sqlHelpers = map[string]int{
	"cmdQuery": 2, "strings": 1, "intList": 1, "StringList": 1, "InsertID": 1, "refsTx": 1,
	"scanAttachments": 1, "scanFilters": 1, "scanSprints": 1, "ScanSprintsFor": 2, "scanVersions": 1, "scanWorklogs": 1,
	"rows": 0, "exec": 0, "column": 0,
}

// sqlArg — SQL-аргумент вызова: Query/QueryRow/Exec/Prepare (и их Context-варианты) любого получателя,
// включая интерфейсы, и обёртки из sqlHelpers.
func sqlArg(call *ast.CallExpr, info *types.Info) (ast.Expr, string) {
	var name string
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		name = f.Sel.Name
	case *ast.Ident:
		name = f.Name
	default:
		return nil, ""
	}
	idx, ok := sqlHelpers[name]
	switch {
	case ok:
	case sqlCalls[name]:
		idx = 0
	case strings.HasSuffix(name, "Context") && sqlCalls[strings.TrimSuffix(name, "Context")]:
		idx = 1
	default:
		return nil, ""
	}
	if ctxFirst(call, info) && !strings.HasSuffix(name, "Context") && !ok {
		idx++ // pgx: conn.Exec(ctx, sql, …)
	}
	if len(call.Args) <= idx {
		return nil, "" // r.URL.Query() и прочие тёзки без запроса
	}
	return call.Args[idx], name
}

// fragmentVar — переменная, в которой копится SQL или его куски.
func fragmentVar(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	switch id.Name {
	case "q", "query", "where", "cond", "conds", "wh", "clauses", "sqlText":
		return true
	}
	return false
}

// ctxFirst — первый аргумент context.Context (pgx: conn.Exec(ctx, sql)), запрос тогда следующий.
func ctxFirst(call *ast.CallExpr, info *types.Info) bool {
	if len(call.Args) == 0 {
		return false
	}
	tv, ok := info.Types[call.Args[0]]
	return ok && tv.Type != nil && tv.Type.String() == "context.Context"
}

type loader struct {
	fset  *token.FileSet
	ctxt  build.Context
	root  string
	pkgs  map[string]*types.Package
	infos map[string]*types.Info
	files map[string][]*ast.File
	std   types.Importer
}

func (l *loader) Import(path string) (*types.Package, error) {
	if !strings.HasPrefix(path, modPath) {
		return l.std.Import(path)
	}
	if p, ok := l.pkgs[path]; ok {
		return p, nil
	}
	dir := filepath.Join(l.root, strings.TrimPrefix(strings.TrimPrefix(path, modPath), "/"))
	bp, err := l.ctxt.ImportDir(dir, 0)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, n := range bp.GoFiles {
		f, err := parser.ParseFile(l.fset, filepath.Join(dir, n), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	conf := types.Config{Importer: l, Error: func(error) {}}
	p, _ := conf.Check(path, l.fset, files, info)
	l.pkgs[path], l.infos[path], l.files[path] = p, info, files
	return p, nil
}

func moduleRoot(t *testing.T) string {
	dir, _ := os.Getwd()
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			t.Fatal("go.mod не найден")
		}
	}
}

// findings — все вызовы с неконстантным запросом: «файл:функция» → число и строки.
func findings(t *testing.T, tags []string) map[string][]string {
	root := moduleRoot(t)
	l := &loader{fset: token.NewFileSet(), ctxt: build.Default, root: root, pkgs: map[string]*types.Package{},
		infos: map[string]*types.Info{}, files: map[string][]*ast.File{}, std: importer.Default()}
	l.ctxt.BuildTags = tags
	l.ctxt.CgoEnabled = false
	var paths []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if n := d.Name(); n == ".git" || n == "node_modules" || n == "testdata" {
				return filepath.SkipDir
			}
			if bp, e := l.ctxt.ImportDir(p, 0); e == nil && len(bp.GoFiles) > 0 {
				rel, _ := filepath.Rel(root, p)
				paths = append(paths, modPath+"/"+filepath.ToSlash(rel))
			}
		}
		return nil
	})
	out := map[string][]string{}
	for _, path := range paths {
		if _, err := l.Import(path); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		info := l.infos[path]
		for _, f := range l.files[path] {
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				record := func(pos token.Pos, what string) {
					p := l.fset.Position(pos)
					rel, _ := filepath.Rel(root, p.Filename)
					key := filepath.ToSlash(rel) + ":" + fd.Name.Name
					out[key] = append(out[key], fmt.Sprintf("%d %s", p.Line, what))
				}
				nonConst := func(e ast.Expr) bool {
					tv, ok := info.Types[e]
					return !ok || tv.Value == nil
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.CallExpr:
						// where = append(where, X) и им подобные: кусок условия собирают и в слайсе.
						if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "append" && len(n.Args) > 1 && fragmentVar(n.Args[0]) {
							for _, a := range n.Args[1:] {
								if nonConst(a) {
									record(a.Pos(), "append")
								}
							}
							return true
						}
						if arg, name := sqlArg(n, info); arg != nil && nonConst(arg) {
							record(n.Pos(), name)
						}
					case *ast.AssignStmt:
						// q += X: запрос дописывают кусками.
						if n.Tok == token.ADD_ASSIGN && len(n.Lhs) == 1 && fragmentVar(n.Lhs[0]) && nonConst(n.Rhs[0]) {
							record(n.Pos(), "+=")
						}
					}
				return true
				})
			}
		}
	}
	return out
}

func TestSQLArgumentsAreConstant(t *testing.T) {
	for _, tags := range [][]string{nil, {"pg"}} {
		t.Run(strings.Join(append([]string{"tags"}, tags...), "-"), func(t *testing.T) {
			got := findings(t, tags)
			var keys []string
			for k := range got {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				ex, ok := exceptions[k]
				switch {
				case !ok:
					t.Errorf("%q: {%d, \"\"}, // %s", k, len(got[k]), strings.Join(got[k], ", "))
				case ex.n != len(got[k]):
					t.Errorf("%s: неконстантных запросов %d, в реестре %d (%s): новая склейка — значение клиента только плейсхолдером", k, len(got[k]), ex.n, strings.Join(got[k], ", "))
				}
			}
			if len(tags) == 0 {
				for k, ex := range exceptions {
					if got[k] == nil && !strings.Contains(ex.why, "[pg]") {
						t.Errorf("%s: в реестре, но запросов нет — уберите запись", k)
					}
				}
			}
		})
	}
}
