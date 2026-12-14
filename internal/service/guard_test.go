package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writeMethods — методы *store.Store, которые меняют состояние: вне internal/service и
// internal/store их звать нельзя, запись идёт через Service.
var writeMethods = set(
	"Write", "TaskUnits", "SprintRepo", "SprintUnits", "AdminRepo", "UserRepo", "UserUnits", "SessionRepo", "NotificationRepo", "NotificationUnits", "PlanReads", "LinkUnits", "CommentUnits", "EntryRepo", "WorklogRepo", "WorklogUnits", "AttachRepo", "AttachUnits", "AttachFiles", "PlanReply", "Create", "CreateRaw", "Update", "UpdateWithBefore", "UpdateSnap", "Bulk", "BulkEdit",
	"Comment", "Link", "LinkAdded", "Unlink", "Move", "Plan",
	"EditComment", "DeleteComment", "PurgeCommentHistory", "Attach", "DeleteAttachment",
	"MarkRead", "Watch", "LogWork", "DeleteWorklog",
	"Audit", "AuditRepo", "Users", "Members", // журнал и пользователи: право проверяет Service
	"CreateFilter", "UpdateFilter", "DeleteFilter",
	"CreateSprint", "UpdateSprint", "StartSprint", "CompleteSprint", "DeleteSprint",
	"CreateVersion", "UpdateVersion", "ReleaseVersion", "UnreleaseVersion", "DeleteVersion",
	"CreateProject", "UpdateProject", "ArchiveProject", "UnarchiveProject", "DeleteProject",
	"CreateWorkflow", "SaveWorkflow", "DeleteWorkflow", "SetProjectWorkflow",
	"CreateLabel", "UpdateLabel", "MergeLabel", "DeleteLabel", "SetChecklists", "SetBoardSettings",
	"CreateUser", "UpdateUser", "SetPassword", "SetMember", "EnsureOwner",
	"CreateSession", "RevokeSession",
	"SeedOwnerPassword", "DropChecklistTemplates", "PruneNotifications", "GCFiles",
)

// allowed — что пакеты вне сервиса делают с хранилищем напрямую: запуск и уборка до того, как поднят обработчик.
var allowed = map[string]map[string]bool{
	"app": set("DropChecklistTemplates", "GCFiles"),
}

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

// isStorePtr — тип *store.Store; addFields собирает имена таких полей, параметров и результатов.
func isStorePtr(e ast.Expr) bool {
	st, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := st.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Store" && isIdent(sel.X, "store")
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func addFields(m map[string]bool, fl *ast.FieldList) {
	if fl == nil {
		return
	}
	for _, f := range fl.List {
		if isStorePtr(f.Type) {
			for _, n := range f.Names {
				m[n.Name] = true
			}
		}
	}
}

// violations — вызовы запрещённых методов хранилища в исходниках пакета pkg (имя файла -> текст).
// Поля типа *store.Store собираются по всему пакету: структура и метод лежат в разных файлах.
func violations(t *testing.T, pkg string, srcs map[string]any) []string {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	fields := map[string]bool{}
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
		ast.Inspect(f, func(n ast.Node) bool {
			if st, ok := n.(*ast.StructType); ok {
				addFields(fields, st.Fields)
			}
			return true
		})
	}
	var out []string
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			vars := map[string]bool{}
			addFields(vars, fn.Recv)
			addFields(vars, fn.Type.Params)
			addFields(vars, fn.Type.Results)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.FuncLit:
					addFields(vars, x.Type.Params)
				case *ast.ValueSpec:
					if x.Type != nil && isStorePtr(x.Type) {
						for _, id := range x.Names {
							vars[id.Name] = true
						}
					}
				}
				return true
			})
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				// Любое обращение к методу, не только вызов: значение a.store.BulkEdit тоже запись.
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || !writeMethods[sel.Sel.Name] || allowed[pkg][sel.Sel.Name] {
					return true
				}
				recv := ""
				switch r := sel.X.(type) {
				case *ast.Ident:
					if vars[r.Name] {
						recv = r.Name
					}
				case *ast.SelectorExpr:
					if fields[r.Sel.Name] {
						recv = r.Sel.Name
					}
				}
				if recv != "" {
					out = append(out, fset.Position(sel.Pos()).String()+" "+recv+"."+sel.Sel.Name)
				}
				return true
			})
		}
	}
	sort.Strings(out)
	return out
}

// Ни один пакет, кроме service и store, не пишет в хранилище мимо сервиса.
func TestOnlyServiceWritesToStore(t *testing.T) {
	dirs, err := filepath.Glob("../*")
	if err != nil {
		t.Fatal(err)
	}
	dirs = append(dirs, "../../cmd/doska")
	var bad []string
	for _, d := range dirs {
		pkg := filepath.Base(d)
		if pkg == "service" || pkg == "store" {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(d, "*.go"))
		srcs := map[string]any{}
		for _, p := range files {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			srcs[p] = b
		}
		if len(srcs) > 0 {
			bad = append(bad, violations(t, pkg, srcs)...)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("запись мимо internal/service:\n%s", strings.Join(bad, "\n"))
	}
}

// scenarioCalls — обращения к сценариям записи internal/issue (issue.Bulk и другие) в исходниках пакета.
func scenarioCalls(t *testing.T, srcs map[string]any) []string {
	t.Helper()
	fset := token.NewFileSet()
	var out []string
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		local := issueLocalName(t, f)
		if local == "" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if ok && isIdent(sel.X, local) && issueScenarios[sel.Sel.Name] {
				out = append(out, fset.Position(sel.Pos()).String()+" "+local+"."+sel.Sel.Name)
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

// issueLocalName — имя, под которым файл импортирует internal/issue; пусто — не импортирует. Точечный
// импорт прячет обращения от сторожа, поэтому он ошибка.
func issueLocalName(t *testing.T, f *ast.File) string {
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

// Сценарии записи internal/issue гонит единица работы хранилища: звать их можно только из service и store.
var issueScenarios = set("Create", "Update", "Apply", "Bulk", "RunBatch",
	"CreateSprint", "UpdateSprint", "StartSprint", "CompleteSprint", "DeleteSprint", "Plan", "MoveInBacklog",
	"CreateVersion", "UpdateVersion", "ReleaseVersion", "UnreleaseVersion", "DeleteVersion",
	"CreateFilter", "UpdateFilter", "DeleteFilter",
	"CreateProject", "UpdateProject", "ArchiveProject", "UnarchiveProject", "DeleteProject",
	"CreateWorkflow", "SaveWorkflow", "DeleteWorkflow", "SetProjectWorkflow",
	"CreateLabel", "UpdateLabel", "MergeLabel", "DeleteLabel", "SetChecklists", "SetBoardSettings",
	"CreateUser", "UpdateUser", "SetPassword", "SeedOwnerPassword", "SetMember", "OpenSession", "CloseSession", "Authenticate", "MarkRead", "Watch")

func TestOnlyServiceRunsIssueScenarios(t *testing.T) {
	dirs, err := filepath.Glob("../*")
	if err != nil {
		t.Fatal(err)
	}
	dirs = append(dirs, "../../cmd/doska")
	var bad []string
	for _, d := range dirs {
		switch filepath.Base(d) {
		case "service", "store", "issue":
			continue
		}
		files, _ := filepath.Glob(filepath.Join(d, "*.go"))
		srcs := map[string]any{}
		for _, p := range files {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			srcs[p] = b
		}
		bad = append(bad, scenarioCalls(t, srcs)...)
	}
	if len(bad) > 0 {
		t.Fatalf("сценарии записи мимо internal/service:\n%s", strings.Join(bad, "\n"))
	}
}

func TestGuardCatchesIssueScenarioCall(t *testing.T) {
	const handler = `package web

import "github.com/menkar-dev/doska/internal/issue"

func h() { issue.Bulk(nil, nil, issue.BulkInput{}); _ = issue.RunBatch }
`
	if got := scenarioCalls(t, map[string]any{"h.go": handler}); len(got) != 2 {
		t.Fatalf("ждали два обращения, нашли %v", got)
	}
	const aliased = `package web

import is "github.com/menkar-dev/doska/internal/issue"

func h() { is.Bulk(nil, nil, is.BulkInput{}) }
`
	if got := scenarioCalls(t, map[string]any{"a.go": aliased}); len(got) != 1 {
		t.Fatalf("под псевдонимом ждали одно обращение, нашли %v", got)
	}
	if got := scenarioCalls(t, map[string]any{"c.go": "package web\nfunc ok() { other.Bulk() }\n"}); len(got) != 0 {
		t.Fatalf("ложное срабатывание: %v", got)
	}
}

// Сторож видит прямой вызов Store.Update из обработчика.
func TestGuardCatchesDirectStoreUpdate(t *testing.T) {
	const handler = `package web

import "github.com/menkar-dev/doska/internal/store"

type app struct{ store *store.Store }

func (a *app) apiUpdate(p store.Patch) {
	a.store.Update(nil, 1, p)
}

func viaParam(st *store.Store) { st.Comment(nil, 1, "a", "b") }

func repo(a *app) { issue.Bulk(nil, a.store.TaskUnits(), in) }

func asValue(a *app) { jql.ApplyCommand(nil, a.store, in, a.store.BulkEdit) }
`
	got := violations(t, "web", map[string]any{"h.go": handler})
	if len(got) != 4 {
		t.Fatalf("ждали четыре нарушения, нашли %v", got)
	}
	const clean = `package web

type svc struct{}

func (s svc) Update() {}

func ok(x svc) { x.Update() }
`
	if got := violations(t, "web", map[string]any{"c.go": clean}); len(got) != 0 {
		t.Fatalf("ложное срабатывание: %v", got)
	}
}
