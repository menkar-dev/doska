package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckAuthor(t *testing.T) {
	isUser := func(n string) bool { return n == "alice" || n == "owner" }
	const (
		ok, empty, owner, user = AuthorOK, AuthorEmpty, AuthorOwner, AuthorUser
	)
	cases := []struct {
		name        string
		via         Via
		ownerBearer bool
		author      string
		isUser      func(string) bool
		want        AuthorVerdict
	}{
		{"нулевой актёр (внутренний вызов)", Via(""), false, "owner", isUser, ok},
		{"ui пустая при OwnerBearer", ViaUI, true, "", isUser, ok},
		{"ui пользователь при OwnerBearer", ViaUI, true, "alice", isUser, ok},
		{"rest владелец при OwnerBearer", ViaREST, true, "owner", isUser, ok},
		{"ui пустая", ViaUI, false, "", isUser, ok},
		{"ui владелец", ViaUI, false, "owner", isUser, ok},
		{"ui пользователь", ViaUI, false, "alice", isUser, ok},

		{"rest пустая", ViaREST, false, " ", isUser, empty},
		{"rest owner", ViaREST, false, "owner", isUser, owner},
		{"rest владелец", ViaREST, false, " Владелец ", isUser, owner},
		{"rest me", ViaREST, false, "me", isUser, owner},
		{"rest пользователь", ViaREST, false, "alice", isUser, user},
		{"rest агент", ViaREST, false, "claude-dev", isUser, ok},
		{"rest агент без учётных записей", ViaREST, false, "claude-dev", nil, ok},
		{"rest пустая при OwnerBearer", ViaREST, true, "", isUser, ok},
		{"rest пользователь при OwnerBearer", ViaREST, true, "alice", isUser, ok},

		{"mcp пустая", ViaMCP, false, "", isUser, empty},
		{"mcp владелец", ViaMCP, false, "owner", isUser, owner},
		{"mcp пользователь", ViaMCP, false, "alice", isUser, user},
		{"mcp пользователь, имён не знаем", ViaMCP, false, "alice", nil, ok},
		{"mcp агент", ViaMCP, false, "claude-dev", isUser, ok},
		{"mcp пустая при OwnerBearer", ViaMCP, true, "", isUser, empty},
		{"mcp владелец при OwnerBearer", ViaMCP, true, "me", isUser, owner},
		{"mcp пользователь при OwnerBearer", ViaMCP, true, "alice", isUser, ok},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := Actor{Via: c.via, OwnerBearer: c.ownerBearer}
			if got := CheckAuthor(a, c.author, c.isUser); got != c.want {
				t.Fatalf("CheckAuthor(%s, %q) = %d, ждали %d", c.via, c.author, got, c.want)
			}
		})
	}
}

func TestCanAnyAuthor(t *testing.T) {
	for _, c := range []struct {
		a    Actor
		want bool
	}{
		{Actor{Via: ViaUI, Admin: true}, true},
		{Actor{Via: ViaUI}, false},
		{Actor{Via: ViaREST, Admin: true}, false},
		{Actor{Via: ViaMCP, Admin: true}, false},
		{Actor{}, false},
	} {
		if got := c.a.CanAnyAuthor(); got != c.want {
			t.Errorf("%+v: %v", c.a, got)
		}
	}
}

// allowedOwnerUse — места в web и mcp, где владелец или имя пользователя нужны не для подписи
// записи: показ, вход и сессии, личные сводки. Ключ — «файл:функция» (для переменных пакета —
// имя переменной); значение — причина. Правило подписи (CheckAuthor) вне этого списка.
var allowedOwnerUse = map[string]string{
	"auth.go:routesLogin":     "вход: лимит попыток по нормализованному логину",
	"auth.go:userAuthor":      "сессия: владелец не подменяет ?author=, пользователь — подменяет",
	"issue_view.go:avaColor":  "показ: цвет аватара владельца",
	"issue_view.go:avatar":    "показ: аватар владельца",
	"issue_view.go:issueData": "показ: владелец в списке исполнителей",
	"ui.go:common":            "показ: имя владельца в шапке и непрочитанные",
	"ui.go:funcs":             "показ: isAgent в шаблонах",
	"ui.go:pageDashboard":     "показ: сводка владельца",
	"ui.go:pageInbox":         "показ: входящие владельца",
}

// Сравнение имени автора с владельцем и пользователями живёт только в internal/service: любое
// обращение к store.Owner/OwnerUser/NormAssignee/NormUsername (и к service.OwnerUser/NormUsername, их зеркалу)
// в web и mcp вне списка падает.
func TestAuthorRuleOnlyInService(t *testing.T) {
	banned := map[string]bool{"Owner": true, "OwnerUser": true, "NormAssignee": true, "NormUsername": true}
	used := map[string]bool{}
	var bad []string
	var nFiles int
	guards := map[string]bool{}
	for _, dir := range []string{"../web", "../mcp"} {
		paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) == 0 {
			t.Fatalf("нет файлов в %s", dir)
		}
		for _, p := range paths {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			nFiles++
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range f.Decls {
				name := ""
				switch x := d.(type) {
				case *ast.FuncDecl:
					name = x.Name.Name
					if x.Body != nil && (name == "ownerGuard" || name == "mcpGuard") {
						guards[name] = true
					}
				case *ast.GenDecl:
					for _, sp := range x.Specs {
						if v, ok := sp.(*ast.ValueSpec); ok && len(v.Names) > 0 {
							name = v.Names[0].Name
						}
					}
				}
				key := filepath.Base(p) + ":" + name
				ast.Inspect(d, func(n ast.Node) bool {
					sel, ok := n.(*ast.SelectorExpr)
					if !ok || !(isIdent(sel.X, "store") || isIdent(sel.X, "service")) || !banned[sel.Sel.Name] {
						return true
					}
					if _, ok := allowedOwnerUse[key]; ok {
						used[key] = true
					} else {
						bad = append(bad, fset.Position(sel.Pos()).String()+" "+key+" "+sel.X.(*ast.Ident).Name+"."+sel.Sel.Name)
					}
					return true
				})
			}
		}
	}
	if nFiles == 0 || len(guards) != 2 {
		t.Fatalf("сторож ослеп: файлов %d, сторожей подписи %d из 2", nFiles, len(guards))
	}
	if len(bad) > 0 {
		t.Fatalf("владелец/имя пользователя вне internal/service и списка allowedOwnerUse:\n%s", strings.Join(bad, "\n"))
	}
	for k := range allowedOwnerUse {
		if !used[k] {
			t.Errorf("запись %q в allowedOwnerUse лишняя", k)
		}
	}
}
