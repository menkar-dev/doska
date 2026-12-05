package main

import (
	"regexp"
	"strings"
	"testing"
)

// DOSKA-172: нативных окон браузера в скриптах нет — всё через общие диалоги.
func TestNoNativeDialogsInScriptsDOSKA172(t *testing.T) {
	re := regexp.MustCompile(`(^|[^\w.])(prompt|confirm|alert)\(`)
	files, _ := webFS.ReadDir("web/static")
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".js") {
			continue
		}
		b, _ := webFS.ReadFile("web/static/" + f.Name())
		for i, line := range strings.Split(string(b), "\n") {
			if re.MatchString(line) {
				t.Errorf("%s:%d: нативное окно: %s", f.Name(), i+1, strings.TrimSpace(line))
			}
		}
	}
}
