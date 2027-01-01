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
