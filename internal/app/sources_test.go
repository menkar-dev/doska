package app

import (
	"path/filepath"
	"strings"
)

// goSources — исходники всех пакетов доски без тестов и их вспомогательных _kit.go: охранные тесты читают код целиком, а не один каталог.
func goSources() []string {
	var out []string
	for _, dir := range []string{".", "../store", "../workflow", "../i18n"} {
		files, _ := filepath.Glob(dir + "/*.go")
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.go") && !strings.HasSuffix(f, "_kit.go") {
				out = append(out, filepath.ToSlash(f))
			}
		}
	}
	return out
}

// srcKey — имя файла в allow-листе: «x.go» для app, «store/x.go» для остальных пакетов.
func srcKey(p string) string {
	p = strings.TrimPrefix(strings.TrimPrefix(p, "./"), "../")
	return strings.TrimPrefix(p, "app/")
}

// pkgDirOf — каталог пакета (под internal/) для пути из goSources.
func pkgDirOf(p string) string {
	if d := filepath.Dir(p); d != "." {
		return filepath.Base(d)
	}
	return "app"
}
