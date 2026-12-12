package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// DOSKA-172: нативных окон браузера в скриптах нет — всё через общие диалоги.
func TestNoNativeDialogsInScriptsDOSKA172(t *testing.T) {
	re := regexp.MustCompile(`(^|[^\w.])(window\.)?(prompt|confirm|alert)\(`)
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

// Одна форма задачи — один набор ключей ic.*: прежние brd.*/bl.*/iss.* создания убраны из каталога.
func TestIssueCreateKeysUnifiedDOSKA172(t *testing.T) {
	old := []string{"brd.new", "brd.new_hint", "brd.title_ph", "brd.create", "brd.labels_ph", "bl.new", "bl.title", "bl.to_end", "bl.labels", "iss.create", "iss.summary", "iss.labels_ph", "iss.estimation"}
	for _, lang := range []string{"en", "ru"} {
		cat := i18n.Catalogs[lang]
		if len(cat) == 0 {
			t.Fatalf("каталог %s пуст", lang)
		}
		for _, k := range old {
			if _, ok := cat[k]; ok {
				t.Errorf("%s.json: старый ключ создания %s", lang, k)
			}
		}
	}
	for _, f := range []string{"board", "backlog", "task"} {
		b, _ := webFS.ReadFile("web/" + f + ".html")
		if strings.Contains(string(b), `data-form="create"`) {
			t.Errorf("%s.html: своя форма создания задачи", f)
		}
	}
}
