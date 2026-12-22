package web

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Охранный тест: новый текст для пользователя не должен появляться литералом в Go, шаблонах
// и скриптах. Исключения — в i18n_allow.txt, у каждого записана причина.

type guardAllow struct {
	files map[string]bool // «область файл» целиком
	lits  map[string]bool // «область файл литерал»
	used  map[string]bool // литералы, которые что-то реально погасили
}

func loadGuardAllow(t *testing.T) guardAllow {
	t.Helper()
	f, err := os.Open("i18n_allow.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	a := guardAllow{files: map[string]bool{}, lits: map[string]bool{}, used: map[string]bool{}}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, " | ")
		if len(parts) != 4 || strings.TrimSpace(parts[3]) == "" {
			t.Fatalf("i18n_allow.txt: нужен формат «область | файл | литерал или * | причина»: %q", line)
		}
		scope, file, lit := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), parts[2]
		if lit = strings.TrimSpace(lit); lit == "*" {
			a.files[scope+" "+file] = true
		} else {
			a.lits[scope+" "+file+" "+lit] = true
		}
	}
	return a
}

var (
	reProseCap   = regexp.MustCompile(`^[A-Z][a-z]+ [A-Za-z(«%]`)
	reProseParen = regexp.MustCompile(`^\s+\([a-z]+\)$`)
	reProseLower = regexp.MustCompile(`^[a-z]+( [a-z]+){2,}`)
	reSQLStart   = regexp.MustCompile(`(?i)^\s*(select|insert|update|delete|create|alter|drop|with|pragma|begin|commit)\b`)
)

// isProse — литерал похож на текст для человека: кириллица, «Заглавное слово …» или три слова подряд.
// Одиночные слова («Saved», «Unassigned») не ловятся: это известное ограничение эвристики.
func isProse(s string) bool {
	if reSQLStart.MatchString(s) {
		return false
	}
	if i18n.Cyrillic.MatchString(s) {
		return true
	}
	if strings.ContainsAny(s, "\n=") || strings.Contains(s, "2006") || strings.HasPrefix(s, "Jan ") {
		return false
	}
	return reProseCap.MatchString(s) || reProseParen.MatchString(s) || reProseLower.MatchString(s)
}

// quietCalls — вызовы, чьи строковые аргументы не видит пользователь или сами являются ключом.
var quietCalls = map[string]bool{"log.Printf": true, "log.Println": true, "log.Fatalf": true, "log.Fatal": true,
	"panic": true, "Fld": true, "change": true, "u.change": true, "flag.Bool": true, "flag.String": true}

func calleeName(c *ast.CallExpr) string {
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		if id, ok := fn.X.(*ast.Ident); ok {
			return id.Name + "." + fn.Sel.Name
		}
	}
	return ""
}

// goHardcoded — литералы-тексты в исходнике Go; case-метки и ключи отображений (ввод, а не вывод) не в счёт.
func goHardcoded(src, name string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return []string{"разбор: " + err.Error()}
	}
	var out []string
	var walk func(n ast.Node, quiet bool)
	walk = func(n ast.Node, quiet bool) {
		if n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING && !quiet {
				if s, err := strconv.Unquote(x.Value); err == nil && isProse(s) {
					out = append(out, s)
				}
			}
			return
		case *ast.CaseClause:
			for _, b := range x.Body {
				walk(b, quiet)
			}
			return
		case *ast.KeyValueExpr:
			if _, isLit := x.Key.(*ast.BasicLit); !isLit {
				walk(x.Key, quiet)
			}
			walk(x.Value, quiet)
			return
		case *ast.CallExpr:
			if quietCalls[calleeName(x)] {
				quiet = true
			}
		case *ast.Field:
			return // теги структур
		case *ast.ImportSpec:
			return
		}
		ast.Inspect(n, func(c ast.Node) bool {
			if c == nil || c == n {
				return true
			}
			walk(c, quiet)
			return false
		})
	}
	walk(file, false)
	return out
}

// tplHardcoded — текст узлов и title/aria-label/placeholder/alt шаблона вне {{…}}. Технические
// обозначения (SP, Ctrl, Esc, имена полей JQL) не слова: нужен хотя бы один токен из ≥3 букв
// вне списка обозначений.
var (
	reTplDrop  = regexp.MustCompile(`(?s)\{\{/\*.*?\*/\}\}|<script\b.*?</script>|<style\b.*?</style>|<!--.*?-->`)
	reTplAct   = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	reTplText  = regexp.MustCompile(`>([^<>]*)<`)
	reTplAttr  = regexp.MustCompile(`\b(?:title|aria-label|placeholder|alt)="([^"]*)"`)
	reWordLat  = regexp.MustCompile(`[A-Za-z]{3,}`)
	reWordCyr  = regexp.MustCompile(`[А-Яа-яЁё]{2,}`)
	techTokens = map[string]bool{"Ctrl": true, "Alt": true, "Shift": true, "Esc": true, "Del": true, "Enter": true, "DoR": true, "DoD": true}
)

func tplHardcoded(src string) []string {
	src = reTplDrop.ReplaceAllString(src, "")
	src = reTplAct.ReplaceAllString(src, "\x00")
	var out []string
	check := func(s string) {
		s = strings.TrimSpace(strings.ReplaceAll(html.UnescapeString(s), "\x00", " "))
		if s == "" || strings.ContainsAny(s, "=~") || strings.Contains(s, "()") { // примеры JQL и атрибуты разметки
			return
		}
		words := reWordLat.FindAllString(s, -1)
		real := reWordCyr.MatchString(s)
		for _, w := range words {
			if !techTokens[w] {
				real = true
			}
		}
		if real {
			out = append(out, s)
		}
	}
	for _, m := range reTplText.FindAllStringSubmatch(src, -1) {
		check(m[1])
	}
	for _, m := range reTplAttr.FindAllStringSubmatch(src, -1) {
		check(m[1])
	}
	return out
}

// jsHardcoded — строковые литералы, которые скрипт показывает (textContent, title, placeholder,
// innerHTML, append, say…), но не через T(...): в литерале есть слово из ≥3 букв.
var (
	jsSink = regexp.MustCompile("(?:\\.(?:textContent|innerText|title|placeholder|innerHTML|label)\\s*\\+?=|\\.append\\(|\\.createTextNode\\(|\\bsay\\(|\\bsayUndo\\(|setAttribute\\(\\s*[\"'](?:title|aria-label|placeholder)[\"']\\s*,|\\btext:)\\s*")
	jsStr  = regexp.MustCompile("^(?:\"((?:[^\"\\\\]|\\\\.)*)\"|'((?:[^'\\\\]|\\\\.)*)'|`((?:[^`\\\\]|\\\\.)*)`)")
	reTag  = regexp.MustCompile(`<[^>]*>|\$\{[^}]*\}`)
)

func jsHardcoded(src string) []string {
	src = stripJSComments(src)
	var out []string
	for _, m := range jsSink.FindAllStringIndex(src, -1) {
		lit := jsStr.FindStringSubmatch(src[m[1]:])
		if lit == nil {
			continue
		}
		s := reTag.ReplaceAllString(lit[1]+lit[2]+lit[3], " ")
		if reWordLat.MatchString(s) || i18n.Cyrillic.MatchString(s) {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func guardReport(t *testing.T, scope, file string, found []string, a guardAllow) {
	t.Helper()
	if a.files[scope+" "+file] {
		return
	}
	for _, s := range found {
		if k := scope + " " + file + " " + strings.TrimSpace(s); a.lits[k] {
			a.used[k] = true
		} else {
			t.Errorf("%s %s: текст литералом, нужен ключ каталога: %q", scope, file, s)
		}
	}
}

func TestNoHardcodedUserText(t *testing.T) {
	a := loadGuardAllow(t)
	gofiles := goSources()
	for _, f := range gofiles {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		guardReport(t, "go", srcKey(f), goHardcoded(string(raw), f), a)
	}
	for _, f := range webSources(t, "web/*.html") {
		guardReport(t, "tpl", filepath.Base(f.name), tplHardcoded(f.src), a)
	}
	for _, f := range webSources(t, "web/static/*.js") {
		guardReport(t, "js", filepath.Base(f.name), jsHardcoded(f.src), a)
	}
	// Запись allow-листа, у которой нет файла или которая больше ничего не гасит, — мусор.
	var stale, dead []string
	for k := range a.lits {
		if !a.used[k] {
			dead = append(dead, k)
		}
	}
	sort.Strings(dead)
	if len(dead) > 0 {
		t.Errorf("i18n_allow.txt: записи ничего не гасят: %q", dead)
	}
	for k := range a.files {
		if _, err := os.Stat(guardPath(k)); err != nil {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("i18n_allow.txt: файла нет: %v", stale)
	}
}

type webSrc struct{ name, src string }

func webSources(t *testing.T, pattern string) []webSrc {
	t.Helper()
	names, _ := filepath.Glob(pattern)
	if len(names) == 0 {
		t.Fatalf("нет файлов %s", pattern)
	}
	var out []webSrc
	for _, n := range names {
		raw, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, webSrc{n, string(raw)})
	}
	return out
}

// guardPath — путь файла из ключа «область файл».
func guardPath(key string) string {
	scope, file, _ := strings.Cut(key, " ")
	switch scope {
	case "tpl":
		return filepath.Join("web", file)
	case "js":
		return filepath.Join("web", "static", file)
	}
	if strings.Contains(file, "/") {
		return filepath.Join("..", file)
	}
	return file
}

// Сам охранный тест ловит новый текст: на заведомо плохих заготовках он находит литерал,
// на заведомо хороших — молчит.
func TestHardcodedGuardCatchesFixtures(t *testing.T) {
	badGo := `package p
func f() string { return "Nothing found here" }
func g() string { return "Ничего не найдено" }`
	if got := goHardcoded(badGo, "x.go"); len(got) != 2 {
		t.Errorf("go: ждали 2 находки, есть %v", got)
	}
	goodGo := `package p
import "log"
func f(s string) string {
	log.Printf("Nothing found here: %s", s)
	switch s {
	case "да", "нет":
	}
	_ = map[string]int{"владелец": 1}
	return tr("en", "x.nothing") + "Content-Type" + "SELECT * FROM tasks WHERE id = ?"
}`
	if got := goHardcoded(goodGo, "x.go"); len(got) != 0 {
		t.Errorf("go: ложные находки %v", got)
	}
	if got := tplHardcoded(`<p>Nothing found</p><b title="Open it">{{tr "x"}}</b>`); len(got) != 2 {
		t.Errorf("шаблон: ждали 2 находки, есть %v", got)
	}
	if got := tplHardcoded(`<p>{{tr "x"}} <kbd>Ctrl</kbd> {{.Name}} SP</p><b title="{{tr "y"}}">{{.X}}</b>{{/* Nothing found */}}`); len(got) != 0 {
		t.Errorf("шаблон: ложные находки %v", got)
	}
	if got := jsHardcoded("el.textContent = 'Nothing found'; say(\"Saved\"); b.title = `Close ${x}`;"); len(got) != 3 {
		t.Errorf("js: ждали 3 находки, есть %v", got)
	}
	if got := jsHardcoded("el.textContent = T('js.x'); el.className = 'row'; b.title = ''; // say('Saved')\n"); len(got) != 0 {
		t.Errorf("js: ложные находки %v", got)
	}
}

var (
	reDropBlocks = regexp.MustCompile(`(?s)<(script|style)\b.*?</(script|style)>|<!--.*?-->`)
	reAttrText   = regexp.MustCompile(`\s(?:title|aria-label|placeholder|alt)="([^"]*)"`)
	reHTMLTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	reLatinWord  = regexp.MustCompile(`[A-Za-z][A-Za-z']{2,}`)
)

// visibleText — текст страницы, как его видит пользователь: узлы и подписи атрибутов.
func visibleText(body string) string {
	body = reDropBlocks.ReplaceAllString(body, " ")
	var attrs []string
	for _, m := range reAttrText.FindAllStringSubmatch(body, -1) {
		attrs = append(attrs, m[1])
	}
	return html.UnescapeString(reHTMLTag.ReplaceAllString(body, " ") + " " + strings.Join(attrs, " "))
}

// ruPageData — латиница, которая на русской странице законна: имена статусов и процесса из сида
// (данные, их не переводит каталог), данные тестового стенда, клавиши и поля JQL.
var ruPageData = strings.Fields(`Doska Backlog Code review Device Owner Progress Review Testing Waiting Won't for Standard
	Child Hello Seeded Epic Done Blocked old cur next test work infra INF claude epic
	Default Administrator Developer Viewer administrator developer viewer
	Del dod dor estimate fixVersion key label migration type schema`)

// На русской странице нет английского текста интерфейса: любое латинское слово — из каталога
// ru (термины вроде Burndown) или из данных (ruPageData). Зеркало проверки «нет кириллицы» в английских.
func TestI18nNoEnglishInRussianPages(t *testing.T) {
	known := map[string]bool{}
	for _, w := range ruPageData {
		known[w] = true
	}
	// Слово законно, если оно стоит и в en-, и в ru-значении того же ключа (Burndown, JQL);
	// «Delete» в переводе «Delete — удалить» не оправдывает «Delete» литералом.
	for k, v := range i18n.Catalogs[i18n.LangRU] {
		inEN := map[string]bool{}
		for _, w := range reLatinWord.FindAllString(i18n.Catalogs[i18n.LangEN][k], -1) {
			inEN[strings.ToLower(w)] = true
		}
		for _, w := range reLatinWord.FindAllString(v, -1) {
			if inEN[strings.ToLower(w)] {
				known[w] = true
			}
		}
	}
	srv, tok := i18nServer(t)
	for _, p := range i18nTranslated {
		auth := tok
		if p == "/login" {
			auth = ""
		}
		code, body := i18nGet(t, srv, auth, p, "ru")
		if code != 200 {
			t.Errorf("%s: код %d", p, code)
			continue
		}
		seen := map[string]bool{}
		for _, w := range reLatinWord.FindAllString(visibleText(body), -1) {
			if !known[w] && !seen[w] {
				seen[w] = true
				t.Errorf("%s (ru): английское слово %q", p, w)
			}
		}
	}
}
