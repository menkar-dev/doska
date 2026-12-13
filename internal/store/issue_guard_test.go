package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Репозиторий задач (issues.go) только пишет: решений процесса и спринта, проверок полей
// и отказов invalid в нём нет — они в internal/issue. Чтения для решений лежат отдельно, в issue_reads.go.
var issueRepoForbidden = map[string]bool{
	"workflowOf": true, "SprintMoveStatus": true, "resolveSprint": true, "resolveVersion": true,
	"openVersion": true, "InitialStatus": true, "InitialStatuses": true, "SprintEnterStatus": true,
	"checkTransition": true, "projectWritable": true, "defaultChildType": true, "NormType": true,
	"Invalid": true, "Forbidden": true, "NotFound": true, "Conflict": true,
	"CheckTitle": true, "CheckText": true, "CheckPoints": true, "CheckDate": true, "CheckDue": true,
	"CheckSpan": true, "CheckHours": true, "CheckValue": true, "ParsePriority": true,
	"CanMove": true, "TransitionErr": true, "UnknownStatusErr": true, "MapTo": true, "ReachesCategory": true,
}

func TestIssueRepositoryHasNoDecisions(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "issues.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if fn, ok := n.(*ast.FuncDecl); ok && fn.Name.Name == "Insert" {
			found = true
		}
		if id, ok := n.(*ast.Ident); ok && issueRepoForbidden[id.Name] {
			t.Errorf("%s: %s — решение вне репозитория задач", fset.Position(id.Pos()), id.Name)
		}
		return true
	})
	if !found {
		t.Fatal("в issues.go нет Insert: сторож смотрит не на тот файл")
	}
}

func TestNoCreateTxInStore(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	if len(files) == 0 {
		t.Fatal("сторож не нашёл исходников store")
	}
	fset := token.NewFileSet()
	for _, p := range files {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "createTx" {
				t.Errorf("%s: createTx вернулся в store — сценарий создания в internal/issue", fset.Position(fn.Pos()))
			}
		}
	}
}

// Решения правки и переходов — в internal/issue: в хранилище нет ни updateTx, ни проверок графа процесса,
// ни правила «спринт ⇔ статус», ни проверки DoR/DoD.
var updateDecisions = map[string]bool{
	"updateTx": true, "CanMove": true, "TransitionErr": true, "ReachesCategory": true,
	"SprintLeaveStatus": true, "SprintEnterStatus": true, "checkTransition": true,
	"evalTransitionRules": true, "sprintMoveStatus": true, "CheckTransition": true,
	"applyChecks": true, "ApplyChecks": true,
}

// Переезд проекта на другой процесс (workflow.go) раскладывает карточки по статусам нового — это решение
// миграции процессов, оно уходит из хранилища вместе с ней.
var migrationOnly = map[string]map[string]bool{
	"workflow.go": {"MapTo": true, "UnknownStatusErr": true},
}

func TestStoreHasNoUpdateDecisions(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	if len(files) == 0 {
		t.Fatal("сторож не нашёл исходников store")
	}
	fset := token.NewFileSet()
	for _, p := range files {
		if strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, "_kit.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				// issue.SprintMoveStatus — правило из пакета issue, его зовут планы и отчёты.
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "issue" && x.Sel.Name == "SprintMoveStatus" {
					return false
				}
			case *ast.Ident:
				name := x.Name
				if updateDecisions[name] || name == "SprintMoveStatus" || (name == "MapTo" || name == "UnknownStatusErr") && !migrationOnly[p][name] {
					t.Errorf("%s: %s — решение правки в хранилище, место ему в internal/issue", fset.Position(x.Pos()), name)
				}
			}
			return true
		})
	}
}
