package web

import (
	"path/filepath"
	"strings"
)

// охранные тесты читают код всех пакетов; без тестов и _kit.go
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

// «x.go» для web, «store/x.go» для остальных
func srcKey(p string) string {
	return strings.TrimPrefix(strings.TrimPrefix(p, "./"), "../")
}

func pkgDirOf(p string) string {
	if d := filepath.Dir(p); d != "." {
		return filepath.Base(d)
	}
	return "web"
}
