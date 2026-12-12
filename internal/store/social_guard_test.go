package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Решения связей, комментариев, учёта времени и вложений — в internal/issue: хранилище читает и пишет строки.
// Сторож ловит три обхода: возврат функции-правила в store, правило или сценарий из issue в исходниках
// хранилища, запись в таблицы этих сущностей мимо репозиториев.

// socialRuleFuncs — имена, которым в store нет места: правила (они в issue) и прежние сценарии.
var socialRuleFuncs = map[string]bool{
	"canonLink": true, "reaches": true, "linkPhrases": true, "linkable": true, "linkTx": true, "typeConflict": true,
	"commentRights": true, "parseDuration": true, "remainingMin": true, "checkFileName": true, "projectWritableTask": true,
}

// socialIssueRules — правила и сценарии из issue: зовут их сервис и тестовые помощники, не хранилище.
var socialIssueRules = map[string]bool{
	"CanonLink": true, "AddLink": true, "CheckTypes": true, "RemoveParent": true, "Link": true, "Unlink": true,
	"CommentRights": true, "AddComment": true, "EditComment": true, "DeleteComment": true, "PurgeCommentHistory": true,
	"ParseDuration": true, "CanDeleteWorklog": true, "LogWork": true, "DeleteWorklog": true,
	"CheckFileName": true, "DetectMime": true, "CanDeleteAttachment": true, "Attach": true, "DeleteAttachment": true,
}

func writeTable(table string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b(update(\s+or\s+\w+)?|(insert(\s+or\s+\w+)?|replace)\s+into|delete\s+from)\s+` + table + `\b`)
}

// socialWrites — что пишут запросы со строкой-литералом, и в каких файлах это разрешено.
var socialWrites = []struct {
	table string
	re    *regexp.Regexp
	files map[string]bool
}{
	{"task_links", writeTable("task_links"), map[string]bool{"links.go": true, "schema.go": true}},
	{"entry_revisions", writeTable("entry_revisions"), map[string]bool{"social_repo.go": true, "schema.go": true}},
	{"worklogs", writeTable("worklogs"), map[string]bool{"social_repo.go": true, "schema.go": true}},
	{"attachments", writeTable("attachments"), map[string]bool{"social_repo.go": true, "schema.go": true}},
	{"entries", writeTable("entries"), map[string]bool{"social_repo.go": true, "effects.go": true, "store.go": true, "schema.go": true}},
}

// kitSocialWrites — тестовые помощники, которым разрешено писать эти таблицы напрямую.
var kitSocialWrites = map[string]string{
	"sprint_tails_kit.go": "фикстура базы до миграции хвостов закрытых спринтов",
}

const socialSQLMsg = "вне репозитория"

// socialViolations — нарушения в исходнике одного файла хранилища.
func socialViolations(t *testing.T, fset *token.FileSet, name string, f *ast.File) []string {
	t.Helper()
	var out []string
	local := issueName(t, f)
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Recv == nil && socialRuleFuncs[x.Name.Name] {
				out = append(out, fset.Position(x.Pos()).String()+" func "+x.Name.Name)
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && local != "" && id.Name == local && socialIssueRules[x.Sel.Name] {
				out = append(out, fset.Position(x.Pos()).String()+" "+local+"."+x.Sel.Name)
			}
		case *ast.BasicLit:
			if x.Kind != token.STRING {
				return true
			}
			q, err := strconv.Unquote(x.Value)
			if err != nil {
				return true
			}
			for _, w := range socialWrites {
				if w.re.MatchString(q) && !w.files[name] {
					out = append(out, fset.Position(x.Pos()).String()+" запись в "+w.table+" "+socialSQLMsg)
				}
			}
		}
		return true
	})
	return out
}

func TestStoreHasNoSocialDecisions(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var bad []string
	seen := map[string]bool{}
	for _, p := range files {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		seen[p] = true
		v := socialViolations(t, fset, p, f)
		if strings.HasSuffix(p, "_kit.go") {
			// В тестовых помощниках сценарии issue допустимы, запись SQL — только из перечня.
			var sqlOnly []string
			for _, s := range v {
				if strings.Contains(s, socialSQLMsg) && kitSocialWrites[p] == "" {
					sqlOnly = append(sqlOnly, s)
				}
			}
			v = sqlOnly
		}
		bad = append(bad, v...)
	}
	for _, p := range []string{"social_repo.go", "links.go", "comments.go", "worklog.go", "attachments.go", "social_kit.go"} {
		if !seen[p] {
			t.Fatalf("сторож не нашёл %s", p)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("решения связей, комментариев, учёта времени или вложений в хранилище, место им в internal/issue:\n%s", strings.Join(bad, "\n"))
	}
}

// Каждая таблица, которую сторож стережёт, действительно пишется из своего репозитория: иначе сторож
// смотрел бы не на тот файл.
func TestSocialRepositoriesWriteTheirTables(t *testing.T) {
	fset := token.NewFileSet()
	written := map[string]bool{}
	for _, w := range socialWrites {
		for p := range w.files {
			if p == "schema.go" {
				continue
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Fatalf("сторож не нашёл %s: %v", p, err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if q, err := strconv.Unquote(lit.Value); err == nil && w.re.MatchString(q) {
						written[w.table+"@"+p] = true
					}
				}
				return true
			})
		}
	}
	for _, key := range []string{"task_links@links.go", "entry_revisions@social_repo.go", "worklogs@social_repo.go", "attachments@social_repo.go", "entries@social_repo.go"} {
		if !written[key] {
			t.Fatalf("в %s нет записи, которую сторож разрешает", key)
		}
	}
}

// Сторож видит каждый из обходов; без этого он мог бы молчать, глядя не туда.
func TestSocialGuardCatches(t *testing.T) {
	const src = `package store

import is "github.com/menkar-dev/doska/internal/issue"

func canonLink() {}
func parseDuration() {}
func (s *Store) Method() { is.AddLink(nil, 1, "", 2, ""); is.CommentRights(nil, "", false, false); is.ParseDuration("1h") }
func writes() {
	tx.Exec("INSERT INTO task_links(kind) VALUES (?)")
	tx.Exec("delete from task_links WHERE src = ?")
	tx.Exec("UPDATE entry_revisions SET text = ''")
	tx.Exec("INSERT OR REPLACE INTO worklogs(task_id) VALUES (?)")
	tx.Exec("REPLACE INTO attachments(task_id) VALUES (?)")
	tx.Exec("UPDATE entries SET text = ''")
	tx.Exec("UPDATE OR REPLACE attachments SET size = 0")
	tx.Exec("UPDATE tasks SET updated_at = ?")
}
func calls() { is.Link(nil, nil, 1, "", 2, ""); is.LogWork(nil, nil, 1, nil); is.Attach(nil, nil, 1, "", "", nil) }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := socialViolations(t, fset, "x.go", f); len(got) != 15 {
		t.Fatalf("ждали 15 нарушений, нашли %d: %v", len(got), got)
	}
	// В social_repo.go разрешены записи в ревизии, время, вложения и журнал: остаётся две записи в task_links.
	if got := socialViolations(t, fset, "social_repo.go", f); len(got) != 10 {
		t.Fatalf("в social_repo.go ждали 10 нарушений, нашли %d: %v", len(got), got)
	}
}

// Файл из перечня kitSocialWrites, который перестал писать эти таблицы, — лишнее исключение: уберите его.
func TestSocialKitExceptionsStillWrite(t *testing.T) {
	fset := token.NewFileSet()
	for p := range kitSocialWrites {
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatalf("сторож не нашёл %s: %v", p, err)
		}
		writes := false
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if q, err := strconv.Unquote(lit.Value); err == nil {
					for _, w := range socialWrites {
						writes = writes || w.re.MatchString(q)
					}
				}
			}
			return true
		})
		if !writes {
			t.Errorf("%s больше не пишет стережёные таблицы: уберите его из kitSocialWrites", p)
		}
	}
}
