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
