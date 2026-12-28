// Пакет сторожит склейку SQL: тест разбирает исходники модуля и проверяет аргумент-запрос каждого вызова.
package sqlguard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	fp  string // отпечаток динамических выражений функции, см. fingerprint
	why string
}

var exceptions = map[string]exception{
	"internal/store/entry_repo.go:AppendImported":                 {"5e01b848", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/entry_repo.go:AppendImportedComments":         {"6bede36a", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/import_repo.go:RecordImports":                 {"2dfff138", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/notifications_repo.go:DropEntries":            {"ad4c50c9", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/link_repo.go:InsertImportedLinks":             {"e0f3f4f7", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/notifications_repo.go:RemoveImportWatchers":   {"67030ccd", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/task_tx.go:AddImportedTags":                   {"75f475c2", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/task_tx.go:InsertImported":                    {"3beb7c0f", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/task_tx.go:RememberKeys":                      {"6d5f506c", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/task_tx.go:SetImportedAssignee":               {"1f8c19b9", "число плейсхолдеров `?` по размеру пачки; значения — аргументами"},
	"internal/store/access_kit.go:seeVia":                         {"8e1762a8", "обёртка: table пробрасывается в taskVia, вызывающие передают литерал"},
	"internal/store/access_kit.go:writeVia":                       {"8e1762a8", "обёртка: table пробрасывается в taskVia, вызывающие передают литерал"},
	"internal/jql/jql.go:anyOf":                                   {"1f2c1974", "conds — условия компилятора JQL: колонки из словаря, значения `?`"},
	"internal/store/access.go:visLitKeys":                         {"0cb21604", "ключ проекта вписан литералом только после slugRe (кавычка невозможна)"},
	"internal/store/access_kit.go:taskVia":                        {"45713800", "table — литерал из этого файла"},
	"internal/store/attachment_repo.go:scanAttachments":           {"a7401bcd", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/backend_pg_kit.go:PgTemplate":                 {"d54bfb2b", "[pg] тестовый набор: имя базы генерируется PgRandName"},
	"internal/store/backend_pg_kit.go:openMemSeeded":              {"eaefd22d", "[pg] тестовый набор: имя базы генерируется PgRandName"},
	"internal/store/backup.go:vacuumSnapshot":                     {"6338a84b", "VACUUM INTO не принимает параметр; путь из конфигурации и констант, sqlQuote удваивает кавычки"},
	"internal/store/entry_repo.go:Feed":                           {"245be625", "cond — литералы с `?` и VisSQL, op/order — выбор из двух литералов, LIMIT — int"},
	"internal/store/dialect.go:InsertID":                          {"dbbebdb9", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест: добавляет литерал RETURNING id"},
	"internal/store/filter_repo.go:scanFilters":                   {"ad3a1a32", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/notifications_repo.go:MarkRead":               {"cb9efaa8", "обёртка: запрос собирает markReadQuery и VisSQL, значения клиента — плейсхолдеры"},
	"internal/store/notifications_repo.go:markReadQuery":          {"d978b581", "число плейсхолдеров `?` по длине списка"},
	"internal/store/notifications_repo.go:Notifications":          {"649028bc", "литералы с `?`, VisSQL, op/order — выбор из двух литералов"},
	"internal/store/notifications_repo.go:Unread":                 {"6751e110", "литералы с `?` и VisSQL"},
	"internal/store/pgdriver.go:ExecContext":                      {"514879f0", "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:Prepare":                          {"c4663fa7", "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:PrepareContext":                   {"0607a65f", "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:Query":                            {"f95daa77", "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgdriver.go:QueryContext":                     {"fe580c0d", "драйвер: прозрачная передача уже готового запроса"},
	"internal/store/pgstore.go:MigratePG":                         {"f35ffc71", "текст миграции из embed, не от клиента"},
	"internal/store/review2_kit.go:MustExec":                      {"0ddddfd9", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (тестовый набор)"},
	"internal/store/member_refs_migration.go:migrateMemberRefsPG": {"5807aed2", "текст миграции из embed-файла"},
	"internal/store/schema.go:addEventColumns":                    {"bc597d6a", "table/col — литералы из двух списков в этой же функции"},
	"internal/store/schema.go:applyMigration":                     {"d2060e05", "текст миграции из кода; user_version — int"},
	"internal/store/schema.go:dropBlockedStatus":                  {"2602a238", "order — один из двух литералов"},
	"internal/store/schema.go:mergeSprints":                       {"b40b79cc", "миграция: операторы — литералы цикла"},
	"internal/store/schema.go:preflight":                          {"eee3d9a6", "миграция: операторы — литералы"},
	"internal/store/sprint_repo.go:ClosedMembers":                 {"931e7c33", "where — литерал с `?`, AndTaskVis — слаги VisLit"},
	"internal/store/sprint_tails_migration.go:exec":               {"428293d1", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/sprint_tails_migration.go:rows":               {"349e37e6", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/project_repo.go:PrefixKnown":                  {"e53a64b4", "AndVis — ключи проектов проверенного вида; префикс — плейсхолдером"},
	"internal/store/sprint_repo.go:BurndownTasks":                 {"8432e68c", "литералы с `?` и VisSQL"},
	"internal/store/sprint_repo.go:SprintLoads":                   {"eaeae29d", "литералы с `?` и VisSQL"},
	"internal/store/sprint_repo.go:scanSprints":                   {"39f701a4", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест; sprintColsFor/sprintOrder — литералы"},
	"internal/store/standard_workflow.go:applyStandardWorkflow":   {"48e12369", "d.nowExpr — литерал диалекта"},
	"internal/store/standard_workflow.go:column":                  {"349e37e6", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/standard_workflow.go:exec":                    {"428293d1", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест (миграция)"},
	"internal/store/task_repo.go:Assignees":                       {"1f256829", "AndVis — слаги VisLit, ByteOrder — литерал диалекта"},
	"internal/store/task_repo.go:List":                            {"f4806daf", "where — литералы с `?`, VisSQL, jq.Where/jq.Order из компилятора JQL (колонки из словаря, значения `?`), col — литералы вызовов in(), ORDER BY из словаря, LIMIT — int"},
	"internal/store/schema.go:intList":                            {"03b4233f", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/dialect.go:StringList":                        {"a94b218d", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/project_repo.go:ProjectKeysHint":              {"7bd7ec18", "обёртка: запрос — литерал плюс ByteOrder диалекта (подсказка для сообщения об ошибке)"},
	"internal/store/project_repo.go:UsedPrefixes":                 {"b5f56599", "запросы — литералы, позиция разделителя — выражение диалекта"},
	"internal/store/report_repo.go:OpenCounts":                    {"700f1bbb", "FlowCatSQL/OpenBlockerSQL — константы, vis — VisSQL (плейсхолдеры)"},
	"internal/store/report_repo.go:FlowSums":                      {"f6b86c32", "col — tasks/points, proj — константа или VisSQL"},
	"internal/store/report_repo.go:EpicTotals":                    {"8c379191", "число плейсхолдеров `?` по длине списка, AndVis — слаги"},
	"internal/store/report_repo.go:StatusChangedAt":               {"495262f0", "число плейсхолдеров `?` по длине списка"},
	"internal/store/sprint_repo.go:NextMarked":                    {"b0a21eca", "VisSQL — слаги, значения плейсхолдерами"},
	"internal/store/task_repo.go:refsTx":                          {"f7068ed2", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/demo_repo.go:RemoveDemoRest":                  {"55b9962d", "удаление демо: запросы — литералы, значения плейсхолдерами"},
	"internal/store/sprint_repo.go:first":                         {"03b4233f", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/demo_repo.go:demoRemoveUser":                  {"a3b63bcf", "литералы из таблицы в самой функции"},
	"internal/store/demo_repo.go:exists":                          {"e4db10a7", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/demo_repo.go:freeName":                        {"ff9d86b0", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/demo_repo.go:tasks":                           {"a136377f", "ByteOrder — литерал диалекта"},
	"internal/store/transfer.go:changedRoleSeed":                  {"0556b3e3", "сверка посева прав: три литерала из таблицы в самой функции, значений клиента нет"},
	"internal/store/transfer.go:compare":                          {"d0db9eab", "перенос: имена таблиц, колонок и последовательностей из каталога Postgres (quoteIdent), запросы сверки — литералы xferChecks"},
	"internal/store/transfer.go:liteLines":                        {"f92f6b54", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/transfer.go:pgLines":                          {"18228c08", "обёртка: запрос приходит аргументом, места вызова проверяет этот же тест"},
	"internal/store/transfer.go:readSource":                       {"45645724", "перенос: имена таблиц и колонок из каталога Postgres, в кавычках quoteIdent"},
	"internal/store/transfer.go:setSequence":                      {"93439c61", "перенос: имена таблицы и колонки из каталога Postgres, в кавычках quoteIdent"},
	"internal/store/transfer.go:writeTarget":                      {"12e6f938", "перенос: имена таблиц из каталога Postgres, в кавычках quoteIdent"},
}

var sqlCalls = map[string]bool{"Query": true, "QueryRow": true, "Exec": true, "Prepare": true}

// sqlHelpers — обёртки модуля, которым запрос или кусок условия приходит аргументом: имя → номер аргумента.
var sqlHelpers = map[string]int{
	"intList": 2, "StringList": 2, "InsertID": 2, "refsTx": 2,
	"scanAttachments": 2, "scanFilters": 1, "scanSprints": 2,
	"rows": 0, "exec": 0, "column": 0,
	"seeVia": 1, "writeVia": 1, "MustExec": 2, "taskVia": 1,
	"liteLines": 2, "pgLines": 2,
	"exists": 1, "freeName": 1, "first": 1,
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
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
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

// finding — функция с неконстантным SQL: места (для сообщений), выражения (для отпечатка) и признак «принимает запрос».
type finding struct {
	lines, exprs []string
	takesSQL     bool
}

// fingerprint — 8 hex sha256 от отсортированных выражений: правка динамического SQL в записанной
// функции меняет его, даже если число мест прежнее.
func fingerprint(exprs []string) string {
	u := map[string]bool{}
	for _, e := range exprs {
		u[e] = true
	}
	var all []string
	for e := range u {
		all = append(all, e)
	}
	sort.Strings(all)
	sum := sha256.Sum256([]byte(strings.Join(all, "\n")))
	return hex.EncodeToString(sum[:4])
}

func isString(info *types.Info, e ast.Expr) bool {
	tv, ok := info.Types[e]
	if !ok || tv.Type == nil {
		return true // тип не определился — считаем строкой: лучше лишнее в отпечатке
	}
	b, ok := tv.Type.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsString != 0
}

// findings — функции с неконстантным SQL: «файл:функция» → находки.
// В отпечаток такой функции идут все её неконстантные строковые `+`, `+=`, Sprintf, WriteString
// и append строк — независимо от имени переменной.
func findings(t *testing.T, tags []string) map[string]*finding {
	root := moduleRoot(t)
	l := newLoader(root, tags)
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
	out := map[string]*finding{}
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
				var found, extras, lines []string
				note := func(pos token.Pos, what, expr string) {
					found = append(found, what+": "+expr)
					lines = append(lines, fmt.Sprintf("%d %s", l.fset.Position(pos).Line, what))
				}
				nonConst := func(e ast.Expr) bool {
					tv, ok := info.Types[e]
					return (!ok || tv.Value == nil) && !fragSQL(info, e)
				}
				inner := map[ast.Node]bool{}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.BinaryExpr:
						if n.Op == token.ADD && !inner[n] && nonConst(n) && isString(info, n) {
							extras = append(extras, "+: "+types.ExprString(n))
						}
						if n.Op == token.ADD {
							inner[n.X], inner[n.Y] = true, true
						}
					case *ast.CallExpr:
						sel, _ := n.Fun.(*ast.SelectorExpr)
						switch {
						case sel != nil && (sel.Sel.Name == "Sprintf" || sel.Sel.Name == "Fprintf" || sel.Sel.Name == "Join" || sel.Sel.Name == "Replace" || sel.Sel.Name == "ReplaceAll"):
							extras = append(extras, "Sprintf: "+types.ExprString(n))
						case sel != nil && sel.Sel.Name == "WriteString" && len(n.Args) == 1 && nonConst(n.Args[0]):
							extras = append(extras, "WriteString: "+types.ExprString(n))
						}
						// where = append(where, X) и им подобные: кусок условия собирают и в слайсе.
						if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "append" && len(n.Args) > 1 {
							for _, a := range n.Args[1:] {
								if nonConst(a) && (isString(info, a) || n.Ellipsis.IsValid()) {
									extras = append(extras, "append: "+types.ExprString(a))
									if fragmentVar(n.Args[0]) {
										note(a.Pos(), "append", types.ExprString(a))
									}
								}
							}
							return true
						}
						if arg, name := sqlArg(n, info); arg != nil && nonConst(arg) {
							note(n.Pos(), name, types.ExprString(arg))
						}
					case *ast.AssignStmt:
						// q += X: запрос дописывают кусками.
						if n.Tok == token.ADD_ASSIGN && len(n.Lhs) == 1 && nonConst(n.Rhs[0]) && isString(info, n.Rhs[0]) {
							expr := types.ExprString(n.Lhs[0]) + " += " + types.ExprString(n.Rhs[0])
							extras = append(extras, "+=: "+expr)
							if fragmentVar(n.Lhs[0]) {
								note(n.Pos(), "+=", expr)
							}
						}
					}
					return true
				})
				if len(found) == 0 {
					continue
				}
				pos := l.fset.Position(fd.Pos())
				rel, _ := filepath.Rel(root, pos.Filename)
				key := filepath.ToSlash(rel) + ":" + fd.Name.Name
				fn := out[key]
				if fn == nil {
					fn = &finding{}
					out[key] = fn
				}
				fn.lines = append(fn.lines, lines...)
				fn.exprs = append(fn.exprs, found...)
				fn.exprs = append(fn.exprs, extras...)
				for _, fld := range fd.Type.Params.List {
					if id, ok := fld.Type.(*ast.Ident); ok && id.Name == "string" {
						for _, nm := range fld.Names {
							switch nm.Name {
							case "q", "query", "where", "table", "sql":
								fn.takesSQL = true
							}
						}
					}
				}
			}
		}
	}
	return out
}

// isHelper — имя распознаётся как приёмник SQL: из sqlHelpers или Query/Exec/Prepare.
func isHelper(name string) bool {
	_, ok := sqlHelpers[name]
	return ok || sqlCalls[name] || (strings.HasSuffix(name, "Context") && sqlCalls[strings.TrimSuffix(name, "Context")])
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
				fn := got[k]
				fp := fingerprint(fn.exprs)
				ex, ok := exceptions[k]
				switch {
				case !ok:
					t.Errorf("%q: {%q, \"\"}, // %s", k, fp, strings.Join(fn.lines, ", "))
				case ex.fp != fp:
					t.Errorf("%s: динамический SQL изменился (отпечаток %s, в реестре %s; места: %s). Убедитесь, что значение клиента идёт плейсхолдером, "+
						"пересмотрите причину и обновите отпечаток в exceptions", k, fp, ex.fp, strings.Join(fn.lines, ", "))
				}
				if ok && fn.takesSQL && !isHelper(k[strings.LastIndex(k, ":")+1:]) {
					t.Errorf("%s: функция принимает запрос или его кусок параметром, но её нет в sqlHelpers — вызывающие не проверяются", k)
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

// fragSQL — вызов SQL() у sqlq.Frag: текст фрагмента по построению состоит из констант и `?`,
// так что такой аргумент равен константе, а его сборку стережёт тип, а не реестр.
func fragSQL(info *types.Info, e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "SQL" {
		return false
	}
	tv, ok := info.Types[sel.X]
	return ok && tv.Type != nil && tv.Type.String() == modPath+"/internal/sqlq.Frag"
}

func newLoader(root string, tags []string) *loader {
	l := &loader{fset: token.NewFileSet(), ctxt: build.Default, root: root, pkgs: map[string]*types.Package{},
		infos: map[string]*types.Info{}, files: map[string][]*ast.File{}, std: importer.Default()}
	l.ctxt.BuildTags = tags
	l.ctxt.CgoEnabled = false
	return l
}

const sqlqPath = modPath + "/internal/sqlq"

// ctors — все экспортируемые функции и методы sqlq, возвращающие Frag. Новая попадает сюда осознанно:
// каждая такая функция — ещё один способ собрать запрос, и она обязана принимать только константы и плейсхолдеры.
var ctors = map[string]bool{"Const": true, "Arg": true, "In": true, "Cat": true, "Join": true}

// trusted — конструкторы, чей параметр lit обходится дженериком или reflect; им верим только при прямом вызове
// с константным текстом.
var trusted = map[string]bool{"Const": true, "Join": true}

func isFrag(t types.Type) bool { return t != nil && t.String() == sqlqPath+".Frag" }

// fragViolations — места, где Frag собран в обход типа: Const/Join как значение, вызов с неконстантным текстом,
// литерал Frag вне sqlq. Строки номеров — для сравнения с фикстурой.
func fragViolations(fset *token.FileSet, files []*ast.File, info *types.Info, pkg string) []int {
	var out []int
	for _, f := range files {
		called := map[*ast.Ident]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				var id *ast.Ident
				switch fn := n.Fun.(type) {
				case *ast.SelectorExpr:
					id = fn.Sel
				case *ast.Ident:
					id = fn
				}
				if id == nil {
					return true
				}
				fo, _ := info.Uses[id].(*types.Func)
				if fo == nil || fo.Pkg() == nil || fo.Pkg().Path() != sqlqPath || !trusted[fo.Name()] {
					return true
				}
				called[id] = true
				if len(n.Args) == 0 || info.Types[n.Args[0]].Value == nil {
					out = append(out, fset.Position(n.Pos()).Line)
				}
			case *ast.CompositeLit:
				if pkg != sqlqPath && isFrag(info.Types[n].Type) {
					out = append(out, fset.Position(n.Pos()).Line)
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || called[id] {
				return true
			}
			if fo, _ := info.Uses[id].(*types.Func); fo != nil && fo.Pkg() != nil && fo.Pkg().Path() == sqlqPath && trusted[fo.Name()] {
				out = append(out, fset.Position(id.Pos()).Line)
			}
			return true
		})
	}
	return out
}

// sqlqSum — отпечаток sqlq.go: любая правка пакета, которому sqlguard доверяет, — осознанная (перепроверить конструкторы и обновить).
const sqlqSum = "deb43581f8dd5fee230dfa707fd141a0e4a6f2d673642e9fa41c5cb66b4ff584"

func TestSqlqPinned(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(moduleRoot(t), "internal/sqlq/sqlq.go"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n")))); got != sqlqSum {
		t.Fatalf("sqlq.go изменён (%s): Frag не должен принимать строку времени выполнения — перепроверьте и обновите sqlqSum", got)
	}
}

func TestFragCannotBeForged(t *testing.T) {
	for _, tags := range [][]string{nil, {"pg"}} {
		fragCannotBeForged(t, tags)
	}
}

func fragCannotBeForged(t *testing.T, tags []string) {
	l := newLoader(moduleRoot(t), tags)
	var paths []string
	filepath.WalkDir(l.root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if n := d.Name(); n == ".git" || n == "node_modules" || n == "testdata" {
				return filepath.SkipDir
			}
			if bp, e := l.ctxt.ImportDir(p, 0); e == nil && len(bp.GoFiles) > 0 {
				rel, _ := filepath.Rel(l.root, p)
				paths = append(paths, modPath+"/"+filepath.ToSlash(rel))
			}
		}
		return nil
	})
	for _, p := range paths {
		if _, err := l.Import(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		for _, line := range fragViolations(l.fset, l.files[p], l.infos[p], p) {
			t.Errorf("%s:%d: Frag собран в обход конструкторов sqlq", p, line)
		}
	}

	// Закреплённый список: новый конструктор Frag вносят в ctors осознанно.
	files, info := l.files[sqlqPath], l.infos[sqlqPath]
	if len(files) == 0 {
		t.Fatal("пакет sqlq не загрузился")
	}
	got := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() || fd.Type.Results == nil {
				continue
			}
			for _, r := range fd.Type.Results.List {
				if isFrag(info.Types[r.Type].Type) {
					got[fd.Name.Name] = true
				}
			}
		}
	}
	for n := range got {
		if !ctors[n] {
			t.Errorf("sqlq.%s возвращает Frag, но не внесена в ctors: проверьте, что она не принимает строку времени выполнения", n)
		}
	}
	for n := range ctors {
		if !got[n] {
			t.Errorf("sqlq.%s в ctors, но функции нет", n)
		}
	}
}

// Каждый обход из фикстуры обязан дать находку, иначе правило ничего не стережёт.
func TestFragRuleCatchesBypasses(t *testing.T) {
	l := newLoader(moduleRoot(t), nil)
	const p = modPath + "/internal/sqlguard/testdata/bypass"
	if _, err := l.Import(p); err != nil {
		t.Fatal(err)
	}
	if len(l.files[p]) == 0 {
		t.Fatal("фикстура не загрузилась")
	}
	want := map[int]bool{}
	src, err := os.ReadFile(filepath.Join(l.root, "internal/sqlguard/testdata/bypass/bypass.go"))
	if err != nil {
		t.Fatal(err)
	}
	for i, ln := range strings.Split(string(src), "\n") {
		if strings.Contains(ln, "// want") {
			want[i+1] = true
		}
	}
	if len(want) < 6 {
		t.Fatalf("в фикстуре %d обходов, ждали не меньше 6", len(want))
	}
	got := map[int]bool{}
	for _, line := range fragViolations(l.fset, l.files[p], l.infos[p], p) {
		got[line] = true
	}
	for line := range want {
		if !got[line] {
			t.Errorf("обход на строке %d не пойман", line)
		}
	}
	for line := range got {
		if !want[line] {
			t.Errorf("ложная находка на строке %d", line)
		}
	}
}

func TestFragSQLTrustIsNarrow(t *testing.T) {
	l := newLoader(moduleRoot(t), nil)
	const p = modPath + "/internal/sqlguard/testdata/bypass"
	if _, err := l.Import(p); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, f := range l.files[p] {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || len(fd.Body.List) == 0 {
				continue
			}
			trusted := strings.HasPrefix(fd.Name.Name, "Trusted")
			if !trusted && !strings.HasPrefix(fd.Name.Name, "Untrusted") {
				continue
			}
			ret, ok := fd.Body.List[len(fd.Body.List)-1].(*ast.ReturnStmt)
			if !ok || len(ret.Results) != 1 {
				t.Fatalf("%s: нужен return одного выражения", fd.Name.Name)
			}
			seen++
			if got := fragSQL(l.infos[p], ret.Results[0]); got != trusted {
				t.Errorf("%s: fragSQL = %v, ждали %v", fd.Name.Name, got, trusted)
			}
		}
	}
	if seen < 5 {
		t.Fatalf("фикстура доверия: найдено %d случаев из 5", seen)
	}
}
