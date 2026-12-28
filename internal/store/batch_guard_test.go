package store

import (
	"go/ast"
	"testing"
)

var batchDecisions = map[string]bool{
	"bulk": true, "statusForCategory": true, "sprintDeltas": true, "sprintPoints": true, "sprintLoad": true,
	"failureOf": true, "errDryRun": true,
}

func TestStoreHasNoBulkDecisions(t *testing.T) {
	fset, files := storeSources(t)
	for p, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if batchDecisions[x.Name] {
					t.Errorf("%s: %s — решение пакетной правки в хранилище, место ему в internal/issue", fset.Position(x.Pos()), x.Name)
				}
			case *ast.CompositeLit:
				name := ""
				switch tp := x.Type.(type) {
				case *ast.Ident:
					name = tp.Name
				case *ast.SelectorExpr:
					name = tp.Sel.Name
				}
				if name == "BulkError" {
					t.Errorf("%s: BulkError строит internal/issue, не хранилище (%s)", fset.Position(x.Pos()), p)
				}
			}
			return true
		})
	}
}

var batchForbidden = map[string]bool{
	"ValidCategory": true, "AllowedFrom": true, "FirstOf": true, "LoadWorkflow": true,
	"Invalid": true, "NotFound": true, "Conflict": true, "Forbidden": true, "FailureOf": true,
}

func TestBatchRepositoryHasNoDecisions(t *testing.T) {
	fset, files := storeSources(t)
	f, ok := files["task_tx.go"]
	if !ok {
		t.Fatal("нет task_tx.go: сторож смотрит не на тот файл")
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Name.Name == "Savepoint" {
				found = true
			}
		case *ast.Ident:
			if batchForbidden[x.Name] {
				t.Errorf("%s: %s — решение вне internal/issue", fset.Position(x.Pos()), x.Name)
			}
		}
		return true
	})
	if !found {
		t.Fatal("в task_tx.go нет Savepoint: сторож смотрит не на тот файл")
	}
}
