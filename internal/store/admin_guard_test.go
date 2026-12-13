package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Правила и решения настроек доски — в internal/issue; хранилище читает и пишет строки. Сторож смотрит на весь
// пакет (AST по именам, как у соседних шагов) и ловит четыре обхода: отказ валидации, права или событие,
// собранные в хранилище; правило или сценарий из issue, позванные из хранилища; запись в таблицы настроек
// мимо репозитория; функция-правило, вернувшаяся в store.

// bannedCalls — вызовы, которым в хранилище нет места: отказ валидации, права, подтверждение, событие.
// NotFound и Conflict по ключу строки — не правила, но Conflict — это решение о дубликате: он тоже запрещён.
var bannedCalls = map[string]string{
	"i18n.Invalid": "отказ валидации", "i18n.Forbidden": "отказ в праве", "i18n.Conflict": "отказ-конфликт",
	"issue.NewConfirmError": "запрос подтверждения", "issue.Ev": "событие журнала", "issue.Join": "событие журнала",
	"RequireAdmin": "проверка права", "ev": "событие журнала",
	"confirmErr": "запрос подтверждения",
}

// bannedIssue — правила и сценарии настроек из issue: звать их из хранилища нельзя.
var bannedIssue = map[string]bool{
	"CreateVersion": true, "UpdateVersion": true, "ReleaseVersion": true, "UnreleaseVersion": true, "DeleteVersion": true,
	"CheckVersionName": true, "NextVersion": true, "VersionRef": true, "ResolveVersion": true, "OpenVersion": true,
	"CreateFilter": true, "UpdateFilter": true, "DeleteFilter": true, "FilterWritable": true, "CheckFilterName": true,
	"CreateProject": true, "UpdateProject": true, "ArchiveProject": true, "UnarchiveProject": true, "DeleteProject": true,
	"DerivePrefix": true, "NormPrefix": true, "CheckProjectWritable": true, "NormColor": true, "CheckName": true,
	"CreateWorkflow": true, "SaveWorkflow": true, "DeleteWorkflow": true, "SetProjectWorkflow": true, "NoMovesCheck": true,
	"CreateLabel": true, "UpdateLabel": true, "MergeLabel": true, "DeleteLabel": true, "EnsureLabels": true,
	"SetChecklists": true, "SetBoardSettings": true, "ApplyChecks": true,
}

// adminRuleFuncs — имена, которым в store нет места: функции-правила и прежние сценарии.
var adminRuleFuncs = map[string]bool{
	"checkVersionName": true, "reservedName": true, "optDate": true, "resolveVersion": true, "openVersion": true,
	"versionWritable": true, "checkFilterName": true, "checkJQL": true, "filterWritable": true,
	"normColor": true, "checkName": true, "pickPrefix": true, "derivePrefix": true, "normPrefix": true,
	"projectWritable": true, "projectMissing": true, "validateWorkflow": true, "planMoves": true, "applyMoves": true,
	"archivedReopen": true, "diffWorkflow": true, "planWorkflow": true, "planProject": true, "snapshotBefore": true,
	"ensureLabels": true, "labelNameTaken": true, "validateChecklist": true, "detachFromClosedSprint": true,
	"applyChecks": true, "checkItemText": true, "newItemID": true,
}

// leftovers — что в хранилище остаётся от правил вне карточки: файл:функция → почему не перенесено. Запись, которой
// больше нет, — ошибка: уберите её.
var leftovers = map[string]string{
	// Чтения: отказы разбора запроса или фильтра на входе списка, а не решения записи.
	"store.go:List":            "чтение: разбор фильтра списка (отказ по неверному параметру)",
	"filters.go:Search":        "чтение: пустой запрос поиска",
	"comments.go:Activity":     "чтение: вид записей журнала",
	"attachments.go:put":       "ввод вложения: отказ чтения тела (хвост шага 8)",
	"types.go:ResolveRef":      "чтение: разбор ссылки на задачу, им пользуется и JQL",
	"types.go:ResolveAny":      "чтение: ссылка на задачу из JSON",
	"sprints.go:resolveSprint": "порт сценариев создания и правки: выбор спринта (DOSKA-213)",
	"notify.go:MarkRead":       "уведомления, не настройки доски (DOSKA-213)",
	"notify.go:Watch":          "уведомления, не настройки доски (DOSKA-213)",
	// Пользователи и членство — отдельная подсистема, сценарий для неё в этом шаге не заводился.
	"users.go:CreateUser":         "пользователи и членство: нет сценария (DOSKA-213)",
	"users.go:UpdateUser":         "пользователи и членство: нет сценария (DOSKA-213)",
	"users.go:SetPassword":        "пользователи и членство: нет сценария (DOSKA-213)",
	"users.go:SetMember":          "пользователи и членство: нет сценария (DOSKA-213)",
	"users.go:Members":            "пользователи и членство: чтение только для администратора",
	"users.go:Users":              "пользователи и членство: чтение только для администратора",
	"users.go:checkPasswordRules": "пользователи и членство: нет сценария (DOSKA-213)",
	"users.go:requireWrite":       "право записи в проект: решает принципал",
	"users.go:RequireAdmin":       "право администратора: определение, которым пользуются сценарии",
	"social_repo.go:RequireAdmin": "порт сценариев комментариев: право берётся у принципала",
	"sprint_repo.go:RequireAdmin": "порт сценариев спринта: право берётся у принципала",
	"admin_repo.go:RequireAdmin":  "порт сценариев настроек: право берётся у принципала",
	// Обёртки событий для остального кода хранилища (пользователи, чеклисты).
	"events.go:ev": "обёртка над issue.Ev для users.go",
	// Порты сценариев создания и правки: правило в issue, вызов сводит его с чтениями единицы работы.
	"issue_reads.go:ProjectWritable":      "правило в issue.CheckProjectWritable",
	"issue_reads.go:ResolveVersion":       "правило в issue.ResolveVersion",
	"issue_reads.go:OpenVersion":          "правило в issue.OpenVersion",
	"issues.go:EnsureLabels":              "правило в issue.EnsureLabels",
	"social_repo.go:CheckProjectWritable": "порт вложений: правило в issue.CheckProjectWritable",
	"types.go:backfillTypesAndKeys":       "миграция схемы №5 выводит префиксы той же функцией, что и сценарий проекта",
}

func writeTableRe(table string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b(update(\s+or\s+\w+)?|(insert(\s+or\s+\w+)?|replace)\s+into|delete\s+from)\s+` + table + `\b`)
}

// adminTableWrites — таблицы настроек: где их разрешено писать запросами со строкой-литералом.
var adminTableWrites = []struct {
	table string
	re    *regexp.Regexp
	files map[string]string
}{
	{"versions", writeTableRe("versions"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"saved_filters", writeTableRe("saved_filters"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"workflows", writeTableRe("workflows"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса"}},
	{"workflow_statuses", writeTableRe("workflow_statuses"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса"}},
	{"workflow_transitions", writeTableRe("workflow_transitions"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса"}},
	{"labels", writeTableRe("labels"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"projects", writeTableRe("projects"), map[string]string{"admin_repo.go": "репозиторий", "schema.go": "схема и миграции", "types.go": "номер задачи и миграция префиксов", "issues.go": "сквозной номер", "standard_workflow.go": "посев стандартного процесса"}},
	{"audit", writeTableRe("audit"), map[string]string{"workflow.go": "запись журнала настроек (audit)", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса", "types.go": "миграция №5"}},
	{"flow_daily", writeTableRe("flow_daily"), map[string]string{"admin_repo.go": "репозиторий", "reports.go": "срез потока по дням", "schema.go": "схема и миграции"}},
}

// kitAdminWrites — тестовые помощники, которым разрешено писать эти таблицы напрямую.
var kitAdminWrites = map[string]string{
	"store_kit.go": "FreeStandardWorkflow: фикстура процесса без переходов",
}

const adminSQLMsg = "вне репозитория настроек"

func issueAlias(f *ast.File) string {
	for _, im := range f.Imports {
		if strings.HasSuffix(strings.Trim(im.Path.Value, `"`), "/internal/issue") {
			if im.Name != nil {
				return im.Name.Name
			}
			return "issue"
		}
	}
	return ""
}

func i18nAlias(f *ast.File) string {
	for _, im := range f.Imports {
		if strings.HasSuffix(strings.Trim(im.Path.Value, `"`), "/internal/i18n") {
			if im.Name != nil {
				return im.Name.Name
			}
			return "i18n"
		}
	}
	return ""
}

// adminFinding — одно нарушение: функция верхнего уровня и что в ней найдено.
type adminFinding struct{ fn, what string }

// adminViolations — нарушения в одном файле: вызовы запрещённого, функции-правила, запись в таблицы настроек.
func adminViolations(t *testing.T, fset *token.FileSet, name string, f *ast.File) (calls []adminFinding, sql []string) {
	t.Helper()
	iss, i18 := issueAlias(f), i18nAlias(f)
	for _, im := range f.Imports {
		if im.Name != nil && im.Name.Name == "." {
			t.Fatalf("%s: точечный импорт — сторож не увидит обращений", name)
		}
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if adminRuleFuncs[fd.Name.Name] {
			calls = append(calls, adminFinding{fd.Name.Name, "func " + fd.Name.Name})
		}
		if fd.Body == nil {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				key := ""
				switch c := x.Fun.(type) {
				case *ast.Ident:
					key = c.Name
				case *ast.SelectorExpr:
					if id, ok := c.X.(*ast.Ident); ok {
						switch {
						case i18 != "" && id.Name == i18:
							key = "i18n." + c.Sel.Name
						case iss != "" && id.Name == iss:
							if bannedIssue[c.Sel.Name] {
								calls = append(calls, adminFinding{fd.Name.Name, "issue." + c.Sel.Name})
							}
							key = "issue." + c.Sel.Name
						default:
							if c.Sel.Name == "RequireAdmin" {
								key = "RequireAdmin"
							}
						}
					}
				}
				if _, banned := bannedCalls[key]; banned {
					calls = append(calls, adminFinding{fd.Name.Name, key})
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING {
					return true
				}
				q, err := strconv.Unquote(x.Value)
				if err != nil {
					return true
				}
				for _, w := range adminTableWrites {
					if w.re.MatchString(q) {
						if _, ok := w.files[name]; !ok {
							sql = append(sql, fset.Position(x.Pos()).String()+" запись в "+w.table+" "+adminSQLMsg)
						}
					}
				}
			}
			return true
		})
	}
	return calls, sql
}

func TestStoreHasNoAdminDecisions(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var bad []string
	used := map[string]bool{}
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
		calls, sql := adminViolations(t, fset, p, f)
		if strings.HasSuffix(p, "_kit.go") {
			// В тестовых помощниках сценарии issue допустимы, запись SQL — только из перечня.
			calls = nil
			var only []string
			for _, s := range sql {
				if kitAdminWrites[p] == "" {
					only = append(only, s)
				}
			}
			sql = only
		}
		for _, c := range calls {
			key := p + ":" + c.fn
			if _, ok := leftovers[key]; ok {
				used[key] = true
				continue
			}
			bad = append(bad, key+" "+c.what)
		}
		bad = append(bad, sql...)
	}
	for _, p := range []string{"admin_repo.go", "admin_kit.go", "versions.go", "filters.go", "workflow.go", "boardsettings.go", "checklist.go", "types.go"} {
		if !seen[p] {
			t.Fatalf("сторож не нашёл %s", p)
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("решения настроек доски в хранилище, место им в internal/issue:\n%s", strings.Join(bad, "\n"))
	}
	for k, why := range leftovers {
		if !used[k] {
			t.Errorf("%s — %s: этого нарушения больше нет, уберите запись из leftovers", k, why)
		}
	}
}

// Каждая таблица настроек действительно пишется из репозитория: иначе сторож смотрел бы не на тот файл.
func TestAdminRepositoryWritesItsTables(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "admin_repo.go", nil, 0)
	if err != nil {
		t.Fatalf("сторож не нашёл admin_repo.go: %v", err)
	}
	written := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if q, err := strconv.Unquote(lit.Value); err == nil {
				for _, w := range adminTableWrites {
					if w.re.MatchString(q) {
						written[w.table] = true
					}
				}
			}
		}
		return true
	})
	for _, w := range adminTableWrites {
		if _, ok := w.files["admin_repo.go"]; ok && !written[w.table] {
			t.Errorf("admin_repo.go не пишет %s, а сторож это разрешает", w.table)
		}
	}
}

// Сторож видит каждый из обходов; без этого он мог бы молчать, глядя не туда.
func TestAdminGuardCatches(t *testing.T) {
	const src = `package store

import (
	"github.com/menkar-dev/doska/internal/i18n"
	is "github.com/menkar-dev/doska/internal/issue"
)

func checkName() {}
func (s *Store) checkName() {}
func (s *Store) Method() error {
	is.ReleaseVersion(nil, nil, 1, is.ReleaseInput{})
	_ = is.Ev("k")
	if bad { return i18n.Invalid("err.x") }
	return RequireAdmin(nil)
}
func writes() {
	tx.Exec("INSERT INTO versions(project) VALUES (?)")
	tx.Exec("delete from saved_filters WHERE id = ?")
	tx.Exec("UPDATE OR REPLACE workflows SET name = ''")
	tx.Exec("REPLACE INTO labels(key) VALUES (?)")
	tx.Exec("insert or ignore into versions(project) values (?)")
	tx.Exec("UPDATE tasks SET updated_at = ?")
}
func ev2() error { return i18n.Conflict("err.y") }
func evs() { ev("k"); confirmErr(nil, 0, "k") }
func applyChecks() { is.ApplyChecks(nil, "", "", nil, "", "") }
func (s *Store) checkItemText() {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls, sql := adminViolations(t, fset, "x.go", f)
	// checkName (функцией и методом), ReleaseVersion, Ev, Invalid, RequireAdmin, Conflict, ev, confirmErr,
	// applyChecks (функция и вызов issue.ApplyChecks) и метод checkItemText.
	if len(calls) != 12 {
		t.Fatalf("ждали 12 вызовов, нашли %d: %v", len(calls), calls)
	}
	if len(sql) != 5 {
		t.Fatalf("ждали 5 записей, нашли %d: %v", len(sql), sql)
	}
	// admin_repo.go пишет таблицы настроек — остаётся то, что вне репозитория: чужая таблица tasks не стережётся.
	_, sql = adminViolations(t, fset, "admin_repo.go", f)
	if len(sql) != 0 {
		t.Fatalf("в admin_repo.go ждали 0 нарушений, нашли %v", sql)
	}
	const clean = `package store

import "github.com/menkar-dev/doska/internal/i18n"

func ok() error { return i18n.NotFound("err.nf.x", 1) }
func other() { x.Create() }
`
	f, err = parser.ParseFile(fset, "c.go", clean, 0)
	if err != nil {
		t.Fatal(err)
	}
	if calls, sql := adminViolations(t, fset, "c.go", f); len(calls)+len(sql) != 0 {
		t.Fatalf("ложное срабатывание: %v %v", calls, sql)
	}
}

// Файл из перечня kitAdminWrites, который перестал писать эти таблицы, — лишнее исключение: уберите его.
func TestAdminKitExceptionsStillWrite(t *testing.T) {
	fset := token.NewFileSet()
	for p := range kitAdminWrites {
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatalf("сторож не нашёл %s: %v", p, err)
		}
		writes := false
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if q, err := strconv.Unquote(lit.Value); err == nil {
					for _, w := range adminTableWrites {
						writes = writes || w.re.MatchString(q)
					}
				}
			}
			return true
		})
		if !writes {
			t.Errorf("%s больше не пишет стережёные таблицы: уберите его из kitAdminWrites", p)
		}
	}
}
