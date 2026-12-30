package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const luaEngine = "github.com/arnodel/golua"

// The engine sits behind internal/luarule: its types and its API must not spread.
func TestOnlyLuaruleImportsTheEngine(t *testing.T) {
	root := "../.."
	inside := false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); p != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		for _, im := range f.Imports {
			if !strings.HasPrefix(strings.Trim(im.Path.Value, `"`), luaEngine) {
				continue
			}
			if filepath.ToSlash(filepath.Dir(rel)) != "internal/luarule" {
				t.Errorf("%s imports the Lua engine: go through internal/luarule", filepath.ToSlash(rel))
				continue
			}
			inside = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !inside {
		t.Fatal("internal/luarule does not import the engine: the guard looks at the wrong place")
	}
}
