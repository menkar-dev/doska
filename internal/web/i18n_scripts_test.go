package web

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// тексты скриптов и шаблонов живут в каталоге.

// stripJSComments убирает комментарии // и /* */, не трогая строки в '…', "…" и `…`:
// «//» внутри кавычек — не комментарий, а русский текст в строке — как раз то, что ищет тест.
func stripJSComments(src string) string {
	var b strings.Builder
	rs := []rune(src)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			b.WriteRune(c)
			for i++; i < len(rs); i++ {
				b.WriteRune(rs[i])
				if rs[i] == '\\' && i+1 < len(rs) {
					i++
					b.WriteRune(rs[i])
				} else if rs[i] == c || (rs[i] == '\n' && c != '`') {
					break
				}
			}
		case c == '/' && i+1 < len(rs) && rs[i+1] == '/':
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			b.WriteRune('\n')
		case c == '/' && i+1 < len(rs) && rs[i+1] == '*':
			i += 2
			for i+1 < len(rs) && !(rs[i] == '*' && rs[i+1] == '/') {
				i++
			}
			i++
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func staticScripts(t *testing.T) map[string]string {
	t.Helper()
	entries, err := webFS.ReadDir("web/static")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") {
			raw, err := webFS.ReadFile("web/static/" + e.Name())
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = string(raw)
		}
	}
	if len(out) < 8 {
		t.Fatalf("скриптов в web/static: %d", len(out))
	}
	return out
}

// Все скрипты не содержат русских строк вне комментариев: тексты — в каталоге (ru.json).
func TestI18nScriptsHaveNoCyrillicStrings(t *testing.T) {
	for f, src := range staticScripts(t) {
		for i, line := range strings.Split(stripJSComments(src), "\n") {
			if i18n.Cyrillic.MatchString(line) {
				t.Errorf("%s:%d: кириллица вне комментария: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

func TestStripJSComments(t *testing.T) {
	got := stripJSComments("a // коммент\nb = '//привет' /* блок */ + `//ещё`;\n")
	if strings.Contains(got, "коммент") || strings.Contains(got, "блок") {
		t.Errorf("комментарий остался: %q", got)
	}
	if !strings.Contains(got, "//привет") || !strings.Contains(got, "//ещё") {
		t.Errorf("строка с // потеряна: %q", got)
	}
}

var jsKeyUse = regexp.MustCompile(`\b[Tt]\("(js\.[A-Za-z0-9_.]+)"\s*[,)]`)

// Каждый ключ, который зовёт скрипт, есть в каталоге и едет на страницу со скриптом:
// общие js.app.* и js.<имя скрипта>.*; иначе t() вернул бы голый ключ.
func TestI18nScriptKeysExistAndShip(t *testing.T) {
	for f, src := range staticScripts(t) {
		name := strings.TrimSuffix(f, ".js")
		for _, m := range jsKeyUse.FindAllStringSubmatch(stripJSComments(src), -1) {
			k := m[1]
			if _, ok := i18n.Catalogs[i18n.LangEN][k]; !ok {
				t.Errorf("%s: ключа %q нет в каталоге", f, k)
			}
			ok := false
			for _, g := range jsGroups([]string{"/static/" + f}) {
				if strings.HasPrefix(k, g) {
					ok = true
				}
			}
			if !ok {
				t.Errorf("%s: ключ %q не доедет до страницы (группа %q или js.app.*)", f, k, "js."+name+".")
			}
		}
	}
}

var (
	tplKeyUse = regexp.MustCompile(`(?:\{\{|\()\s*(trn?|trh|\$?\.Tr) "([A-Za-z0-9_.]+)"`)
	goKeyUse  = regexp.MustCompile(`\btr\((?:lang|c\.Lang|langOf\(r\)|defaultLng), "([a-z][A-Za-z0-9_]*\.[A-Za-z0-9_.]+)"|\.Tr\("([a-z][A-Za-z0-9_]*\.[A-Za-z0-9_.]+)"`)
)

// Ключи шаблонов и Go-кода есть в каталоге: опечатка в ключе показала бы пользователю «nav.boad».
func TestI18nTemplateAndGoKeysExist(t *testing.T) {
	check := func(file, k string, plain bool) {
		_, ok := i18n.Catalogs[i18n.LangEN][k]
		_, plural := i18n.Catalogs[i18n.LangEN][k+".one"]
		switch {
		case !ok && !plural:
			t.Errorf("%s: ключа %q нет в каталоге", file, k)
		case plain && !ok:
			t.Errorf("%s: %q — ключ только с формами, нужен trn", file, k)
		case !plain && !plural:
			t.Errorf("%s: trn на ключе %q без форм", file, k)
		}
	}
	entries, _ := webFS.ReadDir("web")
	n := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".html") {
			continue
		}
		raw, _ := webFS.ReadFile("web/" + e.Name())
		for _, m := range tplKeyUse.FindAllStringSubmatch(string(raw), -1) {
			check(e.Name(), m[2], m[1] != "trn")
			n++
		}
	}
	if n < 300 {
		t.Errorf("в шаблонах найдено ключей: %d — регулярка не видит вызовы tr", n)
	}
	files := goSources()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range goKeyUse.FindAllStringSubmatch(string(raw), -1) {
			check(f, m[1]+m[2], true)
		}
	}
}
