package web

import (
	"path/filepath"
	"strings"
)

// goSources — исходники всех пакетов доски без тестов и их вспомогательных _kit.go: охранные тесты читают код целиком, а не один каталог.
func goSources() []string {
	var out []string
	for _, dir := range []string{".", "../store", "../workflow", "../i18n", "../jql", "../view", "../service", "../mcp", "../app", "../issue", "../intake"} {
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

// srcKey — имя файла в allow-листе: «x.go» для web, «store/x.go» для остальных пакетов.
func srcKey(p string) string {
	return strings.TrimPrefix(strings.TrimPrefix(p, "./"), "../")
}

// pkgDirOf — каталог пакета (под internal/) для пути из goSources.
func pkgDirOf(p string) string {
	if d := filepath.Dir(p); d != "." {
		return filepath.Base(d)
	}
	return "web"
}
