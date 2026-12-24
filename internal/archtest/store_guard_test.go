package archtest

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// storeInfra — файлы internal/store вне репозиториев, где запросы допустимы: схема и миграции, посев, бэкап,
// драйвер и диалект pg. Тестовые помощники (*_kit.go, под !prod) в проде не живут. Список только убывает.
var storeInfra = map[string]string{
	"schema.go":                 "схема и миграции",
	"sprint_tails_migration.go": "миграция хвостов закрытых спринтов",
	"directory_migration.go":    "миграция справочника пользователей и токенов",
	"roles_migration.go":        "миграция ролей, групп и схем прав",
	"member_refs_migration.go":  "миграция участников проекта на внешние ключи",
	"standard_workflow.go":      "посев стандартного процесса",
	"backup.go":                 "бэкап",
	"pgdriver.go":               "драйвер pg",
	"pgstore.go":                "открытие pg, миграции и диалект",
	"dialect.go":                "диалект: помощники запросов",
	"transfer.go":               "разовый перенос SQLite → Postgres: читает и пишет все таблицы по каталогу, мимо репозиториев",
}

// storeSQLCalls — методы запроса и Scan; обращение к полю DB (передача базы хелперу) здесь не запрос.
func storeSQLCalls(n ast.Node) bool {
	c, ok := n.(*ast.CallExpr)
	if !ok || len(c.Args) == 0 {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	return ok && sqlCalls[sel.Sel.Name]
}

// storeFileOK — файл репозитория (*_repo.go, *_tx.go), тестовый помощник вне прод-сборки или запись списка
// инфраструктуры.
func storeFileOK(name string, f *ast.File) bool {
	if strings.HasSuffix(name, "_kit.go") {
		return notInProd(f)
	}
	return strings.HasSuffix(name, "_repo.go") || strings.HasSuffix(name, "_tx.go") ||
		strings.HasSuffix(name, "_test.go") || storeInfra[name] != ""
}

// notInProd — файл исключён из сборки с тегом prod (//go:build ... !prod ...).
func notInProd(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			x, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			return !x.Eval(func(tag string) bool { return tag == "prod" })
		}
	}
	return false
}

// isUnitType — тип единицы работы: она раздаёт репозитории над своей tx и сама SQL не пишет.
func isUnitType(name string) bool {
	return strings.HasSuffix(name, "Unit") || strings.HasSuffix(name, "Units")
}

func recvTypeName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	t := fn.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// storeFindings — нарушения в одном файле store: запрос вне файла репозитория и метод единицы работы с запросом.
func storeFindings(t *testing.T, name string, src any) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		hit := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if storeSQLCalls(n) {
				hit = true
			}
			return !hit
		})
		if !hit {
			continue
		}
		fname := funcName(fn)
		switch {
		case isUnitType(recvTypeName(fn)):
			out = append(out, "метод единицы работы с запросом: "+name+":"+fname+" — единица только раздаёт репозитории")
		case !storeFileOK(name, f):
			out = append(out, "запрос вне репозитория: "+name+":"+fname+" — перенеси в *_repo.go")
		}
	}
	return out
}

func TestStoreSQLOnlyInRepos(t *testing.T) {
	files, err := filepath.Glob("../store/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("исходники store не найдены: %v", err)
	}
	var msgs []string
	seen := map[string]bool{}
	for _, p := range files {
		name := filepath.Base(p)
		seen[name] = true
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		msgs = append(msgs, storeFindings(t, name, mustRead(t, p))...)
	}
	for f := range storeInfra {
		if !seen[f] {
			msgs = append(msgs, "запись списка инфраструктуры больше не нужна: "+f+" — удали")
		}
	}
	sort.Strings(msgs)
	if len(msgs) > 0 {
		t.Fatalf("сторож слоя DAO:\n%s", strings.Join(msgs, "\n"))
	}
}

const storeFixture = `package store

type fooUnit struct{}

func (u fooUnit) Read() { u.q.QueryRowContext(ctx, "select 1").Scan(&v) }

func (u fooUnit) Fine() { _ = u.Repo() }

func helper(q Querier) { q.ExecContext(ctx, "x") }

func noSQL(r *http.Request) { _ = r.URL.Query(); s.Scan() }

func pass(s *Store) { use(s.DB) }
`

func TestStoreGuardSelf(t *testing.T) {
	got := storeFindings(t, "mix.go", storeFixture)
	if len(got) != 2 || !strings.Contains(got[0]+got[1], "mix.go:fooUnit.Read") || !strings.Contains(got[0]+got[1], "mix.go:helper") {
		t.Fatalf("ловит не то: %v", got)
	}
	// репозиторий и инфраструктура допустимы, но метод единицы работы с запросом — нет и там
	got = storeFindings(t, "foo_repo.go", storeFixture)
	if len(got) != 1 || !strings.Contains(got[0], "единицы работы") {
		t.Fatalf("метод единицы в репозитории не пойман: %v", got)
	}
	if got = storeFindings(t, "schema.go", storeFixture); len(got) != 1 {
		t.Fatalf("инфраструктура: %v", got)
	}
	// помощник *_kit.go допустим только вне прод-сборки
	if got = storeFindings(t, "foo_kit.go", storeFixture); len(got) != 2 {
		t.Fatalf("kit без !prod пропущен: %v", got)
	}
	if got = storeFindings(t, "foo_kit.go", "//go:build !prod\n\n"+storeFixture); len(got) != 1 {
		t.Fatalf("kit под !prod: %v", got)
	}
}
