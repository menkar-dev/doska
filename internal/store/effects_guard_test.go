package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func storeSources(t *testing.T) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	paths, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[p] = f
	}
	if len(files) == 0 {
		t.Fatal("сторож не нашёл исходников store")
	}
	return fset, files
}

var insertNotification = regexp.MustCompile(`(?i)(insert(\s+or\s+\w+)?|replace)\s+into\s+notifications`)

// Строки notifications пишет только репозиторий уведомлений: кого уведомлять, решает internal/issue.
func TestNotificationsWrittenOnlyByRepository(t *testing.T) {
	fset, files := storeSources(t)
	inRepo := false
	for p, f := range files {
		if p == "schema.go" {
			continue // триггеры схемы
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !insertNotification.MatchString(s) {
				return true
			}
			if p == "notifications_repo.go" {
				inRepo = true
			} else {
				t.Errorf("%s: INSERT INTO notifications вне репозитория уведомлений", fset.Position(lit.Pos()))
			}
			return true
		})
	}
	if !inRepo {
		t.Fatal("в notifications_repo.go нет INSERT INTO notifications: сторож смотрит не на тот файл")
	}
}

// Событие журнала строит сценарий в internal/issue; хранилище его только кодирует и читает.
func TestEventsNotBuiltInStore(t *testing.T) {
	fset, files := storeSources(t)
	for p, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if buildsEvent(n) {
				t.Errorf("%s (%s): событие журнала строится в хранилище — его выпускает сценарий в internal/issue", fset.Position(n.Pos()), p)
			}
			return true
		})
	}
}

// Сторож узнаёт каждый способ построить событие; без этого он мог бы молчать, глядя не туда.
func TestEventsGuardCatchesBuilders(t *testing.T) {
	const src = `package store

import (
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

func a() { _ = ev("ev.x") }
func b() { _ = issue.Ev("ev.x"); _ = issue.Join() }
func c() { _ = i18n.M{Key: "ev.x"} }
func ok() { _ = i18n.M{Key: "err.x"}; other.Ev("ev.x") }
`
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	ast.Inspect(f, func(x ast.Node) bool {
		if buildsEvent(x) {
			n++
		}
		return true
	})
	if n != 4 {
		t.Fatalf("ждали 4 события, нашли %d", n)
	}
}

var evBuilders = map[string]bool{"ev": true, "evJoin": true, "evJoinWith": true}

// buildsEvent — вызов ev/evJoin/issue.Ev/issue.Join или литерал i18n.M с ключом ev.*.
func buildsEvent(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.CallExpr:
		switch f := x.Fun.(type) {
		case *ast.Ident:
			return evBuilders[f.Name]
		case *ast.SelectorExpr:
			pkg, ok := f.X.(*ast.Ident)
			return ok && pkg.Name == "issue" && (f.Sel.Name == "Ev" || f.Sel.Name == "Join")
		}
	case *ast.CompositeLit:
		sel, ok := x.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "M" {
			return false
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "i18n" {
			return false
		}
		for _, e := range x.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Key" {
				if v, ok := kv.Value.(*ast.BasicLit); ok && strings.HasPrefix(strings.Trim(v.Value, "`\""), "ev.") {
					return true
				}
			}
		}
	}
	return false
}

// Репозитории журнала и уведомлений только пишут: правил упоминаний, блокеров и «кого будить» в них нет.
var effectRules = map[string]bool{
	"Mentions": true, "WakesAssignee": true, "BlockedDependents": true, "BlockerEntry": true,
	"IsServiceName": true, "IsClosed": true, "ev": true, "Ev": true, "Owner": true, "serviceNames": true,
}

func TestEffectRepositoriesHaveNoRules(t *testing.T) {
	fset, files := storeSources(t)
	found := false
	for _, p := range []string{"effects.go", "notifications_repo.go"} {
		f, ok := files[p]
		if !ok {
			t.Fatalf("нет %s: сторож смотрит не на тот файл", p)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x.Name.Name == "AppendEvent" {
					found = true
				}
			case *ast.Ident:
				if effectRules[x.Name] {
					t.Errorf("%s: %s — правило эффектов вне internal/issue", fset.Position(x.Pos()), x.Name)
				}
			}
			return true
		})
	}
	if !found {
		t.Fatal("в effects.go нет AppendEvent: сторож смотрит не на тот файл")
	}
}
