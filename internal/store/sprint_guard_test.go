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

var sprintScenarioFuncs = map[string]bool{
	"insertSprintTx": true, "applySprintInput": true, "sprintChanges": true, "checkSprintName": true,
	"sprintWritable": true, "nextSprint": true,
	"rankBetween": true, "rankAfter": true, "spacedRanks": true,
}

var issueRules = map[string]bool{
	"CheckSprintName": true, "SprintChanges": true, "CheckSprintWritable": true, "CheckRunningEdit": true,
	"StartDates": true, "ContinuedName": true, "ParseTailChoice": true, "AskTail": true, "CheckTailTarget": true,
	"CheckDeletable": true, "AskDeleteConfirm": true, "RankBetween": true, "MoveInBacklog": true, "Plan": true,
	"CreateSprint": true, "UpdateSprint": true, "StartSprint": true, "CompleteSprint": true, "DeleteSprint": true,
}

// Выбор ключа переноса — только в issue.MoveInBacklog.
var allowedRule = map[string]map[string]bool{
	"task_tx.go": {"RankAfter": true, "SpacedRanks": true},
}

var rankRules = map[string]bool{"RankAfter": true, "SpacedRanks": true}

var writeTables = []struct {
	re    *regexp.Regexp
	files map[string]bool
}{
	{regexp.MustCompile(`(?i)\b(update|(insert(\s+or\s+\w+)?|replace)\s+into|delete\s+from)\s+sprints\b`), map[string]bool{"sprint_repo.go": true, "schema.go": true}},
	{regexp.MustCompile(`(?i)\b(update|(insert(\s+or\s+\w+)?|replace)\s+into|delete\s+from)\s+sprint_tasks\b`), map[string]bool{"sprint_repo.go": true, "schema.go": true, "sprint_tails_migration.go": true}},
	{regexp.MustCompile(`(?i)\bset\b[^;]*\brank\s*=`), map[string]bool{"task_tx.go": true, "schema.go": true}},
}

func issueName(t *testing.T, f *ast.File) string {
	t.Helper()
	for _, im := range f.Imports {
		if !strings.HasSuffix(strings.Trim(im.Path.Value, `"`), "/internal/issue") {
			continue
		}
		switch {
		case im.Name == nil:
			return "issue"
		case im.Name.Name == ".":
			t.Fatalf("%s: точечный импорт internal/issue — сторож не увидит обращений", f.Name.Name)
		case im.Name.Name == "_":
			return ""
		}
		return im.Name.Name
	}
	return ""
}

func sprintViolations(t *testing.T, fset *token.FileSet, name string, f *ast.File) []string {
	t.Helper()
	var out []string
	local := issueName(t, f)
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if sprintScenarioFuncs[x.Name.Name] {
				out = append(out, fset.Position(x.Pos()).String()+" func "+x.Name.Name)
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && local != "" && id.Name == local {
				switch {
				case issueRules[x.Sel.Name]:
					out = append(out, fset.Position(x.Pos()).String()+" "+local+"."+x.Sel.Name)
				case rankRules[x.Sel.Name] && !allowedRule[name][x.Sel.Name]:
					out = append(out, fset.Position(x.Pos()).String()+" "+local+"."+x.Sel.Name)
				}
			}
		case *ast.BasicLit:
			if x.Kind != token.STRING {
				return true
			}
			q, err := strconv.Unquote(x.Value)
			if err != nil {
				return true
			}
			for _, w := range writeTables {
				if w.re.MatchString(q) && !w.files[name] {
					out = append(out, fset.Position(x.Pos()).String()+" запись «"+w.re.String()+"» вне репозитория спринта")
				}
			}
		}
		return true
	})
	return out
}

var kitSprintWrites = map[string]string{
	"sprint_tails_kit.go": "фикстура базы до заморозки состава спринта (миграция хвостов)",
}

func kitSQLOnly(name string, v []string) []string {
	var out []string
	for _, s := range v {
		if strings.Contains(s, "вне репозитория спринта") && kitSprintWrites[name] == "" {
			out = append(out, s)
		}
	}
	return out
}

func TestStoreHasNoSprintDecisions(t *testing.T) {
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
		v := sprintViolations(t, fset, p, f)
		if strings.HasSuffix(p, "_kit.go") {
			v = kitSQLOnly(p, v)
		}
		if p == seedFile {
			v = slices.DeleteFunc(v, func(s string) bool { return strings.Contains(s, "вне репозитория") })
		}
		bad = append(bad, v...)
	}
	for _, p := range []string{"sprint_repo.go", "task_tx.go", "store.go"} {
		if !seen[p] {
			t.Fatalf("сторож не нашёл %s", p)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("решения спринта и ранга в хранилище, место им в internal/issue:\n%s", strings.Join(bad, "\n"))
	}
}

func TestSprintGuardCatches(t *testing.T) {
	const src = `package store

import is "github.com/menkar-dev/doska/internal/issue"

func (s *Store) StartSprint2() { tx.Exec("UPDATE sprints SET state = 'active'") }
func nextSprint() {}
func rank() { is.RankBetween("a", "b"); is.CheckSprintName("x"); is.SpacedRanks(3) }
func hidden() { tx.Exec("update tasks set rank = ? where id = ?") }
func sneaky() {
	tx.Exec("INSERT OR IGNORE INTO sprints(name) VALUES (?)")
	tx.Exec("replace into sprint_tasks(task_id) values (?)")
	tx.Exec("DELETE FROM sprint_tasks WHERE sprint_id = ?")
	tx.Exec("UPDATE tasks SET status = ?, rank = ? WHERE id = ?")
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := sprintViolations(t, fset, "x.go", f); len(got) != 10 {
		t.Fatalf("ждали десять нарушений, нашли %d: %v", len(got), got)
	}
	if got := sprintViolations(t, fset, "task_tx.go", f); len(got) != 7 {
		t.Fatalf("в task_tx.go SpacedRanks и «SET rank» разрешены, ждали семь нарушений, нашли %d: %v", len(got), got)
	}
}
