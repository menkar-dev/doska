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

// Файлы, где хранилище ещё само строит события журнала (ev(...)) — по сценариям, которые не перешли в
// сервис. Файла нет в списке — строить события ему нельзя; файл в списке без ev( — убрать из списка.
var eventsStillBuiltHere = map[string]string{
	"attachments.go":   "вложения",
	"boardsettings.go": "настройки доски",
	"checklist.go":     "правила чек-листов",
	"comments.go":      "комментарии",
	"filters.go":       "фильтры",
	"issues.go":        "снятие родителя",
	"links.go":         "связи",
	"sprints.go":       "спринты",
	"store.go":         "ранг в бэклоге",
	"users.go":         "пользователи",
	"versions.go":      "версии",
	"workflow.go":      "процессы и проекты",
	"worklog.go":       "учёт времени",
}

func TestEventsNotBuiltInStoreOutsideLegacyList(t *testing.T) {
	fset, files := storeSources(t)
	built := map[string]bool{}
	for p, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if d, ok := n.(*ast.FuncDecl); ok && d.Recv == nil && evBuilders[d.Name.Name] {
				return false // определения обёрток
			}
			if buildsEvent(n) {
				built[p] = true
				if _, listed := eventsStillBuiltHere[p]; !listed {
					t.Errorf("%s: событие журнала строится в хранилище — его выпускает сценарий в internal/issue", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}
	for p := range eventsStillBuiltHere {
		if _, ok := files[p]; !ok {
			t.Errorf("%s в списке, но файла нет", p)
		} else if !built[p] {
			t.Errorf("%s больше не строит события: уберите его из списка", p)
		}
	}
	if len(built) == 0 {
		t.Fatal("сторож не нашёл ни одного ev( — он смотрит не туда")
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
