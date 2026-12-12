package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Сборка образа копирует исходники выборочно: всё, что встраивает go:embed, обязано попадать в COPY.
func TestDockerfileCopiesEmbeddedFiles(t *testing.T) {
	df, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	var globs []string
	for _, line := range strings.Split(string(df), "\n") {
		f := strings.Fields(line)
		if len(f) > 2 && f[0] == "COPY" && !strings.HasPrefix(f[1], "--") {
			globs = append(globs, f[1:len(f)-1]...)
		}
	}
	srcs := goSources()
	embed := regexp.MustCompile(`(?m)^//go:embed (.+)$`)
	for _, src := range srcs {
		if strings.HasSuffix(src, "_test.go") {
			continue
		}
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range embed.FindAllStringSubmatch(string(b), -1) {
			for _, p := range strings.Fields(m[1]) {
				ok := false
				full := "internal/" + pkgDirOf(src) + "/" + p
				for _, g := range globs {
					g = strings.TrimSuffix(g, "/")
					if hit, _ := filepath.Match(g, full); hit || g == full || strings.HasPrefix(full, g+"/") {
						ok = true
					}
				}
				if !ok {
					t.Errorf("%s встраивает %s, а Dockerfile его не копирует", src, p)
				}
			}
		}
	}
}
