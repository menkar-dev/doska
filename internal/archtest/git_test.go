package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A connector and its contract know nothing of the board: no store, no issues, no service.
func TestGitConnectorsStandAlone(t *testing.T) {
	const module = "github.com/menkar-dev/doska/"
	for _, dir := range []string{"../gitserver", "../github"} {
		n := 0
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			n++
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, i := range f.Imports {
				p, _ := strconv.Unquote(i.Path.Value)
				rest, ours := strings.CutPrefix(p, module)
				if ours && !strings.HasPrefix(rest, "internal/gitserver") && !strings.HasPrefix(rest, "internal/github") {
					t.Errorf("%s imports %s", path, p)
				}
			}
			return nil
		})
		if err != nil || n == 0 {
			t.Fatal(dir, n, err)
		}
	}
}
