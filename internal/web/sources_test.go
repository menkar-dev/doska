package web

import (
	"path/filepath"
	"strings"
)

// Guard tests read the code of all packages, without tests and _kit.go.
func goSources() []string {
	var out []string
	for _, dir := range []string{".", "../store", "../workflow", "../i18n", "../jql", "../view", "../service", "../mcp", "../app", "../issue", "../intake", "../extension"} {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil || len(files) == 0 {
			panic("goSources: нет исходников в " + dir)
		}
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.go") && !strings.HasSuffix(f, "_kit.go") {
				out = append(out, filepath.ToSlash(f))
			}
		}
	}
	return out
}

// "x.go" for web, "store/x.go" for the rest.
func srcKey(p string) string {
	return strings.TrimPrefix(strings.TrimPrefix(p, "./"), "../")
}

func pkgDirOf(p string) string {
	if d := filepath.Dir(p); d != "." {
		return filepath.Base(d)
	}
	return "web"
}
