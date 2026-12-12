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

// Решения спринта и ранга — в internal/issue: хранилище читает и пишет строки. Сторож ловит четыре обхода:
// возврат функции-сценария в store, правило из issue в исходниках хранилища, запись в таблицы спринта и
// в ранг мимо репозитория, перенос по рангу мимо сервиса.

// sprintScenarioFuncs — имена, которым в store нет места: сценарии (они в issue) и прежние правила.
var sprintScenarioFuncs = map[string]bool{
	"insertSprintTx": true, "applySprintInput": true, "sprintChanges": true, "checkSprintName": true,
	"sprintWritable": true, "nextSprint": true,
	"rankBetween": true, "rankAfter": true, "spacedRanks": true,
}

// issueRules — правила спринта и ранга из issue: зовут их только сценарии, не хранилище.
var issueRules = map[string]bool{
	"CheckSprintName": true, "SprintChanges": true, "CheckSprintWritable": true, "CheckRunningEdit": true,
	"StartDates": true, "ContinuedName": true, "ParseTailChoice": true, "AskTail": true, "CheckTailTarget": true,
	"CheckDeletable": true, "AskDeleteConfirm": true, "RankBetween": true, "MoveInBacklog": true, "Plan": true,
	"CreateSprint": true, "UpdateSprint": true, "StartSprint": true, "CompleteSprint": true, "DeleteSprint": true,
}

// allowedRule — где хранилищу разрешено звать правило ранга: ключ в конец бэклога при создании и
// ключи пересчёта; выбор ключа переноса — только в issue.MoveInBacklog.
var allowedRule = map[string]map[string]bool{
	"issues.go": {"RankAfter": true},
	"store.go":  {"SpacedRanks": true},
}

var rankRules = map[string]bool{"RankAfter": true, "SpacedRanks": true}

// writeTables — что пишут запросы со строкой-литералом, и в каких файлах это разрешено.
var writeTables = []struct {
	re    *regexp.Regexp
	files map[string]bool
}{
	{regexp.MustCompile(`(?i)(update|insert\s+into|delete\s+from)\s+sprints\b`), map[string]bool{"sprint_repo.go": true, "schema.go": true}},
	{regexp.MustCompile(`(?i)insert\s+into\s+sprint_tasks\b`), map[string]bool{"sprint_repo.go": true, "schema.go": true, "sprint_tails_migration.go": true}},
	{regexp.MustCompile(`(?i)\bset\s+rank\s*=`), map[string]bool{"sprint_repo.go": true, "store.go": true, "schema.go": true}},
}

// issueName — имя, под которым файл импортирует internal/issue; пусто — не импортирует.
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

// sprintViolations — нарушения в исходнике одного файла хранилища.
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

func TestStoreHasNoSprintDecisions(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var bad []string
	seen := map[string]bool{}
	for _, p := range files {
		if strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, "_kit.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		seen[p] = true
		bad = append(bad, sprintViolations(t, fset, p, f)...)
	}
	for _, p := range []string{"sprint_repo.go", "sprints.go", "store.go", "issues.go"} {
		if !seen[p] {
			t.Fatalf("сторож не нашёл %s", p)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("решения спринта и ранга в хранилище, место им в internal/issue:\n%s", strings.Join(bad, "\n"))
	}
}

// Сторож видит каждый из обходов; без этого он мог бы молчать, глядя не туда.
func TestSprintGuardCatches(t *testing.T) {
	const src = `package store

import is "github.com/menkar-dev/doska/internal/issue"

func (s *Store) StartSprint2() { tx.Exec("UPDATE sprints SET state = 'active'") }
func nextSprint() {}
func rank() { is.RankBetween("a", "b"); is.CheckSprintName("x"); is.SpacedRanks(3) }
func hidden() { tx.Exec("update tasks set rank = ? where id = ?") }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := sprintViolations(t, fset, "x.go", f); len(got) != 6 {
		t.Fatalf("ждали шесть нарушений, нашли %d: %v", len(got), got)
	}
	if got := sprintViolations(t, fset, "store.go", f); len(got) != 4 {
		t.Fatalf("в store.go SpacedRanks и «SET rank» разрешены, ждали четыре нарушения, нашли %d: %v", len(got), got)
	}
}
