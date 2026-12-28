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
	"RequireAdmin": "проверка права", "RequireWrite": "проверка права записи", "ev": "событие журнала",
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
	"CreateUser": true, "UpdateUser": true, "SetPassword": true, "SeedOwnerPassword": true, "SetMember": true, "CheckPassword": true,
	"OpenSession": true, "CloseSession": true, "Authenticate": true, "PrincipalFor": true, "SessionUser": true, "LoadUser": true, "LoadUserByName": true,
	"MarkRead": true, "Watch": true, "ResolveSprint": true, "RequireAdmin": true, "RequireWrite": true,
}

// adminRuleFuncs — имена, которым в store нет места: функции-правила и прежние сценарии.
var adminRuleFuncs = map[string]bool{
	"checkVersionName": true, "reservedName": true, "optDate": true, "resolveVersion": true, "openVersion": true,
	"versionWritable": true, "checkFilterName": true, "checkJQL": true, "filterWritable": true,
	"normColor": true, "checkName": true, "pickPrefix": true, "derivePrefix": true, "normPrefix": true,
	"projectWritable": true, "projectMissing": true, "validateWorkflow": true, "planMoves": true, "applyMoves": true,
	"archivedReopen": true, "diffWorkflow": true, "planWorkflow": true, "planProject": true, "snapshotBefore": true,
	"ensureLabels": true, "labelNameTaken": true, "validateChecklist": true, "detachFromClosedSprint": true,
	"applyChecks": true, "checkItemText": true, "newItemID": true, "checkPasswordRules": true, "resolveSprint": true,
}

// seedFile — заливка демо-проекта: пишет готовый набор строк во многие таблицы, как перенос базы.
// Сторожа пропускают в нём только SQL записи; правила и события он берёт из issue.
const seedFile = "demo_repo.go"

// leftovers — что в хранилище остаётся от правил вне карточки: файл:функция → почему не перенесено. Запись, которой
// больше нет, — ошибка: уберите её. Остаются чтения с отказом разбора на входе списка и ввод-вывод.
var leftovers = map[string]string{
	"task_repo.go:List":              "чтение: разбор фильтра списка (отказ по неверному параметру)",
	"filters.go:Search":              "чтение: пустой запрос поиска",
	"attachments.go:put":             "ввод-вывод: отказ чтения тела вложения",
	"schema.go:backfillTypesAndKeys": "миграция схемы №5 выводит префиксы той же функцией, что и сценарий проекта",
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
	{"versions", writeTableRe("versions"), map[string]string{"version_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"saved_filters", writeTableRe("saved_filters"), map[string]string{"filter_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"workflows", writeTableRe("workflows"), map[string]string{"workflow_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса"}},
	{"workflow_statuses", writeTableRe("workflow_statuses"), map[string]string{"workflow_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса"}},
	{"workflow_transitions", writeTableRe("workflow_transitions"), map[string]string{"workflow_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса"}},
	{"labels", writeTableRe("labels"), map[string]string{"label_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"projects", writeTableRe("projects"), map[string]string{"project_repo.go": "репозиторий", "schema.go": "схема и миграции", "standard_workflow.go": "посев стандартного процесса",
		"permission_repo.go": "схема прав проекта", "roles_migration.go": "миграция ролей: схема по умолчанию"}},
	{"audit", writeTableRe("audit"), map[string]string{"audit_repo.go": "репозиторий", "schema.go": "схема и миграции", "member_refs_migration.go": "миграция №37: отброшенные участники", "standard_workflow.go": "посев стандартного процесса"}},
	{"flow_daily", writeTableRe("flow_daily"), map[string]string{"project_repo.go": "репозиторий", "report_repo.go": "срез потока по дням", "schema.go": "схема и миграции"}},
	{"users", writeTableRe("users"), map[string]string{"user_repo.go": "репозиторий", "schema.go": "схема и миграции", "directory_migration.go": "миграция справочника: посев агентов"}},
	{"user_identities", writeTableRe("user_identities"), map[string]string{"user_repo.go": "репозиторий", "identity_migration.go": "миграция №38: привязки существующим"}},
	{"api_tokens", writeTableRe("api_tokens"), map[string]string{"token_repo.go": "репозиторий"}},
	{"legacy_token_usage", writeTableRe("legacy_token_usage"), map[string]string{"token_repo.go": "репозиторий"}},
	{"sessions", writeTableRe("sessions"), map[string]string{"session_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"project_members", writeTableRe("project_members"), map[string]string{"schema.go": "схема и миграции", "permission_repo.go": "репозиторий"}},
	{"roles", writeTableRe("roles"), map[string]string{"permission_repo.go": "репозиторий", "roles_migration.go": "миграция ролей: посев"}},
	{"user_groups", writeTableRe("user_groups"), map[string]string{"permission_repo.go": "репозиторий", "roles_migration.go": "миграция ролей: посев"}},
	{"group_members", writeTableRe("group_members"), map[string]string{"permission_repo.go": "репозиторий", "roles_migration.go": "миграция ролей: посев"}},
	{"permission_schemes", writeTableRe("permission_schemes"), map[string]string{"permission_repo.go": "репозиторий", "roles_migration.go": "миграция ролей: посев"}},
	{"scheme_grants", writeTableRe("scheme_grants"), map[string]string{"permission_repo.go": "репозиторий", "roles_migration.go": "миграция ролей: посев"}},
	{"project_role_members", writeTableRe("project_role_members"), map[string]string{"permission_repo.go": "репозиторий", "member_refs_migration.go": "миграция №37", "roles_migration.go": "миграция ролей: посев", "user_repo.go": "зеркало прежних участников"}},
	{"notifications", writeTableRe("notifications"), map[string]string{"notifications_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"watchers", writeTableRe("watchers"), map[string]string{"notifications_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"sprints", writeTableRe("sprints"), map[string]string{"sprint_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"sprint_tasks", writeTableRe("sprint_tasks"), map[string]string{"sprint_repo.go": "репозиторий", "schema.go": "схема и миграции", "sprint_tails_migration.go": "миграция хвостов закрытых спринтов"}},
	{"task_links", writeTableRe("task_links"), map[string]string{"link_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"attachments", writeTableRe("attachments"), map[string]string{"attachment_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"worklogs", writeTableRe("worklogs"), map[string]string{"worklog_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"sprint_burndown", writeTableRe("sprint_burndown"), map[string]string{"sprint_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"tasks", writeTableRe("tasks"), map[string]string{"task_tx.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"task_imports", writeTableRe("task_imports"), map[string]string{"import_repo.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"task_tags", writeTableRe("task_tags"), map[string]string{"task_tx.go": "репозиторий", "schema.go": "схема и миграции"}},
	{"task_keys", writeTableRe("task_keys"), map[string]string{"task_tx.go": "репозиторий", "schema.go": "схема и миграции"}},
}

// kitAdminWrites — тестовые помощники, которым разрешено писать эти таблицы напрямую.
var kitAdminWrites = map[string]string{
	"store_kit.go":        "FreeStandardWorkflow: фикстура процесса без переходов",
	"sprint_tails_kit.go": "фикстура базы до заморозки состава спринта (миграция хвостов)",
	"rules_kit.go":        "фикстура: отметки списков в custom задачи",
	"users_kit.go":        "фикстура: агент с ролью во всех проектах",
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
					if _, isIdent := c.X.(*ast.Ident); !isIdent && c.Sel.Name == "RequireWrite" {
						key = "RequireWrite" // метод правила на модели: PrincipalOf(ctx).RequireWrite(...), p.RequireWrite(...)
					}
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
							if c.Sel.Name == "RequireAdmin" || c.Sel.Name == "RequireWrite" {
								key = c.Sel.Name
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
		if p == seedFile {
			sql = nil
		}
		bad = append(bad, sql...)
	}
	for _, p := range []string{"admin_repo.go", "admin_kit.go", "version_repo.go", "filters.go", "workflow.go", "audit_repo.go", "project_repo.go", "checklist.go", "types.go", "task_tx.go"} {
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
func TestAdminRepositoryWritesItsTables(t *testing.T) { repositoryWritesItsTables(t, "admin_repo.go") }

// То же для задач: tasks, task_tags и task_keys пишет task_tx.go.
func TestTaskRepositoryWritesItsTables(t *testing.T) { repositoryWritesItsTables(t, "task_tx.go") }
func TestLinkRepositoryWritesItsTables(t *testing.T) { repositoryWritesItsTables(t, "link_repo.go") }
func TestAttachmentRepositoryWritesItsTables(t *testing.T) {
	repositoryWritesItsTables(t, "attachment_repo.go")
}

func TestNotificationRepositoryWritesItsTables(t *testing.T) {
	repositoryWritesItsTables(t, "notifications_repo.go")
}

func repositoryWritesItsTables(t *testing.T, file string) {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("сторож не нашёл %s: %v", file, err)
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
		if _, ok := w.files[file]; ok && !written[w.table] {
			t.Errorf("%s не пишет %s, а сторож это разрешает", file, w.table)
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
	tx.Exec("UPDATE sprints SET state = 'closed'")
	tx.Exec("insert into sprint_tasks(sprint_id) select 1")
	tx.Exec("delete from sprint_burndown where sprint_id = ?")
	tx.Exec("INSERT OR REPLACE INTO worklogs(task_id) VALUES (?)")
	tx.Exec("DELETE FROM task_links WHERE src = ?")
	tx.Exec("INSERT INTO task_tags(task_id, tag) VALUES (?, ?)")
	tx.Exec("insert or ignore into task_keys(key, task_id) values (?, ?)")
}
func rw() error { return PrincipalOf(nil).RequireWrite("p") }
func rw2() error { p := PrincipalOf(nil); return p.RequireWrite("p") }
func ev2() error { return i18n.Conflict("err.y") }
func evs() { ev("k"); confirmErr(nil, 0, "k") }
func applyChecks() { is.ApplyChecks(nil, "", "", nil, "", "") }
func (s *Store) checkItemText() {}
func users() { is.CreateUser(nil, nil, is.UserInput{}); is.MarkRead(nil, nil, "", nil, false); is.ResolveSprint(nil, "") }
func (s *Store) checkPasswordRules() {}
func resolveSprint() {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls, sql := adminViolations(t, fset, "x.go", f)
	// checkName (функцией и методом), ReleaseVersion, Ev, Invalid, RequireAdmin, Conflict, ev, confirmErr,
	// applyChecks (функция и вызов issue.ApplyChecks), метод checkItemText, CreateUser, MarkRead, ResolveSprint
	// метод RequireWrite на модели (вызовом и через переменную) и функции checkPasswordRules и resolveSprint.
	if len(calls) != 19 {
		t.Fatalf("ждали 19 вызовов, нашли %d: %v", len(calls), calls)
	}
	if len(sql) != 13 {
		t.Fatalf("ждали 13 записей, нашли %d: %v", len(sql), sql)
	}
	// admin_repo.go пишет таблицы настроек, но не процессов, версий, фильтров и меток: их пишут workflow_repo.go, version_repo.go,
	// filter_repo.go и label_repo.go; задачи (tasks, task_tags, task_keys) пишет только task_tx.go.
	_, sql = adminViolations(t, fset, "admin_repo.go", f)
	if len(sql) != 13 {
		t.Fatalf("в admin_repo.go ждали 13 нарушений (процессы, фильтры, метки, две записи в versions, три таблицы спринтов, работы, связи, три таблицы задач), нашли %v", sql)
	}
	_, sql = adminViolations(t, fset, "version_repo.go", f)
	if len(sql) != 11 {
		t.Fatalf("в version_repo.go ждали 11 чужих записей (фильтры, процессы, метки, три таблицы спринтов, работы, связи, три таблицы задач), нашли %v", sql)
	}
	_, sql = adminViolations(t, fset, "label_repo.go", f)
	if len(sql) != 12 {
		t.Fatalf("в label_repo.go ждали 12 чужих записей (две в versions, фильтры, процессы, три таблицы спринтов, работы, связи, три таблицы задач), нашли %v", sql)
	}
	if _, sql = adminViolations(t, fset, "filter_repo.go", f); len(sql) != 12 {
		t.Fatalf("в filter_repo.go ждали 12 чужих записей (две в versions, процессы, метки, три таблицы спринтов, работы, связи, три таблицы задач), нашли %v", sql)
	}
	// sprint_repo.go пишет три таблицы спринтов и ничего больше из стережёных.
	if _, sql = adminViolations(t, fset, "sprint_repo.go", f); len(sql) != 10 {
		t.Fatalf("в sprint_repo.go ждали 10 чужих записей (две в versions, фильтры, процессы, метки, работы, связи, три таблицы задач), нашли %v", sql)
	}
	// task_tx.go пишет задачи и ничего больше из стережёных: все десять прочих записей — чужие.
	if _, sql = adminViolations(t, fset, "task_tx.go", f); len(sql) != 10 {
		t.Fatalf("в task_tx.go ждали 10 чужих записей (всё, кроме трёх таблиц задач), нашли %v", sql)
	}
	// link_repo.go пишет только связи: все двенадцать прочих записей — чужие.
	if _, sql = adminViolations(t, fset, "link_repo.go", f); len(sql) != 12 {
		t.Fatalf("в link_repo.go ждали 12 чужих записей (всё, кроме связей), нашли %v", sql)
	}
	// Вложения пишет только attachment_repo.go: в link_repo.go такая запись — чужая.
	const files = `package store

func writes() { tx.Exec("DELETE FROM attachments WHERE id = ?") }
`
	ff, err := parser.ParseFile(fset, "f.go", files, 0)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]int{"link_repo.go": 1, "attachment_repo.go": 0} {
		if _, got := adminViolations(t, fset, file, ff); len(got) != want {
			t.Fatalf("в %s ждали %d нарушений, нашли %v", file, want, got)
		}
	}
	// Пользователи и уведомления: каждая таблица пишется только своим репозиторием.
	const people = `package store

func writes() {
	tx.Exec("DELETE FROM sessions WHERE id = ?")
	tx.Exec("insert or replace into users(username) values (?)")
	tx.Exec("UPDATE OR IGNORE notifications SET read_at = ?")
	tx.Exec("delete from project_members WHERE user_id = ?")
	tx.Exec("REPLACE INTO watchers(who) VALUES (?)")
}
`
	pf, err := parser.ParseFile(fset, "p.go", people, 0)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]int{"x.go": 5, "user_repo.go": 4, "session_repo.go": 4, "notifications_repo.go": 3} {
		if _, got := adminViolations(t, fset, file, pf); len(got) != want {
			t.Fatalf("в %s ждали %d нарушений, нашли %v", file, want, got)
		}
	}
	// Проекты и срезы потока пишет только project_repo.go; в admin_repo.go чужие все три таблицы (версии — у version_repo.go).
	const projects = `package store

func writes() {
	tx.Exec("UPDATE projects SET name = ''")
	tx.Exec("DELETE FROM flow_daily WHERE project = ?")
	tx.Exec("INSERT INTO versions(project) VALUES (?)")
}
`
	jf, err := parser.ParseFile(fset, "j.go", projects, 0)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]int{"admin_repo.go": 3, "project_repo.go": 1} {
		if _, got := adminViolations(t, fset, file, jf); len(got) != want {
			t.Fatalf("в %s ждали %d нарушений (проекты), нашли %v", file, want, got)
		}
	}
	// Журнал настроек пишет только audit_repo.go.
	const journal = `package store

func writes() { tx.Exec("INSERT INTO audit(at, author) VALUES (?, ?)") }
`
	af, err := parser.ParseFile(fset, "a.go", journal, 0)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]int{"audit_repo.go": 0, "workflow.go": 1, "user_repo.go": 1} {
		if _, got := adminViolations(t, fset, file, af); len(got) != want {
			t.Fatalf("в %s ждали %d нарушений (журнал), нашли %v", file, want, got)
		}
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

// Пользователи и уведомления: репозиторий из перечня действительно пишет свою таблицу.
func TestPeopleRepositoriesWriteTheirTables(t *testing.T) {
	for _, w := range adminTableWrites {
		for file, why := range w.files {
			if why != "репозиторий" || file == "admin_repo.go" {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatalf("сторож не нашёл %s: %v", file, err)
			}
			wrote := false
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if q, err := strconv.Unquote(lit.Value); err == nil && w.re.MatchString(q) {
						wrote = true
					}
				}
				return true
			})
			if !wrote {
				t.Errorf("%s не пишет %s, а сторож это разрешает", file, w.table)
			}
		}
	}
}
