package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// launchCalls — кто вправе упоминать то, из чего получается запуск агента. Запускает только человек из браузера:
// новое место в MCP, импорте, пакетной правке или фоне — дыра, а не удобство.
var launchCalls = map[string][]string{
	"WithBrowserSession": {"service/run.go", "web/auth.go"},
	"PersonOf":           {"issue/run.go", "service/run.go"},
	"Person":             {"issue/run.go", "issue/runner.go", "service/run.go"},
	"InsertRun":          {"issue/run.go", "issue/run_ports.go", "store/run_repo.go"},
	"Assigned":           {"issue/run.go", "service/run.go", "web/api_runs.go"},
	"launchAssigned":     {"web/api.go", "web/api_runs.go"},
}

func launchPlaces(t *testing.T, name string, src any) map[string]bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && launchCalls[id.Name] != nil {
			out[id.Name] = true
		}
		return true
	})
	return out
}

func TestOnlyBrowserLaunchesAgents(t *testing.T) {
	seen := map[string]bool{}
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel("..", p)
		rel = filepath.ToSlash(rel)
		for name := range launchPlaces(t, rel, mustRead(t, p)) {
			seen[name+" "+rel] = true
			if !slices.Contains(launchCalls[name], rel) {
				t.Errorf("%s упоминает %s: запускать агента может только человек из браузера (docs/agent-launch.ru.md)", rel, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, files := range launchCalls {
		for _, f := range files {
			if !seen[name+" "+f] {
				t.Errorf("запись %s: %s больше не нужна", name, f)
			}
		}
	}
}

func TestLaunchGuardSelf(t *testing.T) {
	got := launchPlaces(t, "mcp/x.go", "package x\n\nfunc F() { svc.Runs().Assigned(service.WithBrowserSession(ctx, id), 1, a) }")
	if !got["Assigned"] || !got["WithBrowserSession"] || len(got) != 2 {
		t.Fatalf("сторож не видит обхода: %v", got)
	}
}
