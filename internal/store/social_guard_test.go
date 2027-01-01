package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var socialRuleFuncs = map[string]bool{
	"canonLink": true, "reaches": true, "linkPhrases": true, "linkable": true, "linkTx": true, "typeConflict": true,
	"commentRights": true, "parseDuration": true, "remainingMin": true, "checkFileName": true, "projectWritableTask": true,
}

var socialIssueRules = map[string]bool{
	"CanonLink": true, "AddLink": true, "CheckTypes": true, "RemoveParent": true, "Link": true, "Unlink": true,
	"CommentRights": true, "AddComment": true, "EditComment": true, "DeleteComment": true, "PurgeCommentHistory": true,
	"ParseDuration": true, "CanDeleteWorklog": true, "LogWork": true, "DeleteWorklog": true,
	"CheckFileName": true, "DetectMime": true, "CanDeleteAttachment": true, "Attach": true, "DeleteAttachment": true,
}

func writeTable(table string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b(update(\s+or\s+\w+)?|(insert(\s+or\s+\w+)?|replace)\s+into|delete\s+from)\s+` + table + `\b`)
}

var socialWrites = []struct {
	table string
	re    *regexp.Regexp
	files map[string]bool
}{
	{"entry_revisions", writeTable("entry_revisions"), map[string]bool{"entry_repo.go": true}},
	{"attachments", writeTable("attachments"), map[string]bool{"attachment_repo.go": true}},
	{"entries", writeTable("entries"), map[string]bool{"entry_repo.go": true, "journal_status_ids.go": true}},
}

var kitSocialWrites = map[string]string{
	"sprint_tails_kit.go": "фикстура базы до миграции хвостов закрытых спринтов",
}

const socialSQLMsg = "вне репозитория"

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
			var sqlOnly []string
			for _, s := range v {
				if strings.Contains(s, socialSQLMsg) && kitSocialWrites[p] == "" {
					sqlOnly = append(sqlOnly, s)
				}
			}
			v = sqlOnly
		}
		if p == seedFile {
			v = slices.DeleteFunc(v, func(s string) bool { return strings.Contains(s, socialSQLMsg) })
		}
		bad = append(bad, v...)
	}
	for _, p := range []string{"link_repo.go", "entry_repo.go", "worklog.go", "attachments.go", "attachment_repo.go", "social_kit.go"} {
		if !seen[p] {
			t.Fatalf("сторож не нашёл %s", p)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("решения связей, комментариев, учёта времени или вложений в хранилище, место им в internal/issue:\n%s", strings.Join(bad, "\n"))
	}
}

// Otherwise the guard would watch the wrong file.
func TestSocialRepositoriesWriteTheirTables(t *testing.T) {
	fset := token.NewFileSet()
	written := map[string]bool{}
	for _, w := range socialWrites {
		for p := range w.files {
			if p == "journal_status_ids.go" {
				continue // the migration only rewrites what is there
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
	for _, key := range []string{"entry_revisions@entry_repo.go", "attachments@attachment_repo.go", "entries@entry_repo.go"} {
		if !written[key] {
			t.Fatalf("в %s нет записи, которую сторож разрешает", key)
		}
	}
}

func TestSocialGuardCatches(t *testing.T) {
	const src = `package store

import is "github.com/menkar-dev/doska/internal/issue"

func canonLink() {}
func parseDuration() {}
func (s *Store) Method() { is.AddLink(nil, 1, "", 2, ""); is.CommentRights(nil, "", false, false); is.ParseDuration("1h") }
func writes() {
	tx.Exec("UPDATE entry_revisions SET text = ''")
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
	if got := socialViolations(t, fset, "x.go", f); len(got) != 12 {
		t.Fatalf("ждали 12 нарушений, нашли %d: %v", len(got), got)
	}
	if got := socialViolations(t, fset, "attachment_repo.go", f); len(got) != 10 {
		t.Fatalf("в attachment_repo.go ждали 10 нарушений, нашли %d: %v", len(got), got)
	}
	if got := socialViolations(t, fset, "entry_repo.go", f); len(got) != 10 {
		t.Fatalf("в entry_repo.go ждали 10 нарушений, нашли %d: %v", len(got), got)
	}
}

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
