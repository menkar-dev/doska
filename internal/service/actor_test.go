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

// Сравнение имени автора с владельцем и пользователями живёт только в internal/service:
// в mcp — нигде, в web — в сторожах подписи.
func TestAuthorRuleOnlyInService(t *testing.T) {
	banned := map[string]bool{"Owner": true, "OwnerUser": true, "NormAssignee": true, "NormUsername": true}
	scan := func(pattern string, only map[string]bool) []string {
		var bad []string
		files, _ := filepath.Glob(pattern)
		for _, p := range files {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil || (only != nil && !only[fn.Name.Name]) {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && isIdent(sel.X, "store") && banned[sel.Sel.Name] {
						bad = append(bad, fset.Position(sel.Pos()).String()+" store."+sel.Sel.Name)
					}
					return true
				})
			}
		}
		return bad
	}
	bad := scan("../mcp/*.go", nil)
	bad = append(bad, scan("../web/*.go", map[string]bool{"ownerGuard": true, "mcpGuard": true})...)
	if len(bad) > 0 {
		t.Fatalf("правило подписи вне internal/service:\n%s", strings.Join(bad, "\n"))
	}
}
