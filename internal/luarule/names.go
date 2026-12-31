package luarule

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	rt "github.com/arnodel/golua/runtime"
	"github.com/arnodel/golua/scanner"
	"github.com/arnodel/golua/token"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/nearest"
)

const doskaName = "doska"

// NameError is a name under doska that the board does not have.
type NameError struct {
	File         string
	Line, Column int
	Name         string
	Near         []string // what may be meant, the closest first
}

func (e *NameError) Place() string { return fmt.Sprintf("%s:%d:%d", e.File, e.Line, e.Column) }

func (e *NameError) Error() string { return fmt.Sprintf("%s: there is no %s", e.Place(), e.Name) }

// apiNames are read from the engine: "pick", "rule", "rule.status". A table maps to true.
var apiNames = sync.OnceValue(func() map[string]bool {
	r, env := newRuntime()
	registerAPI(r, env, nil, newLoaded(), map[*rt.Table]Verdict{})
	registerReads(r, env, newLoaded(), Limits{}, nil)
	names := map[string]bool{}
	var walk func(string, *rt.Table)
	walk = func(prefix string, tb *rt.Table) {
		for k := rt.NilValue; ; {
			next, v, ok := tb.Next(k)
			if !ok || next.IsNil() {
				return
			}
			k = next
			s, _ := k.ToString()
			group, isTable := v.TryTable()
			// a name under settings is for the manifest to know
			isTable = isTable && prefix+s != luaapi.Settings.Name
			if names[prefix+s] = isTable; isTable {
				walk(prefix+s+".", group)
			}
		}
	}
	if tb, ok := env.Get(rt.StringValue(doskaName)).TryTable(); ok {
		walk("", tb)
	}
	return names
})

// CheckNames refuses a name of doska.* that is not in the API and that no file of the package sets itself. A file that
// does not scan is left to Compile.
func CheckNames(files []File) error {
	known, own := apiNames(), map[string]bool{}
	type use struct {
		file string
		path []*token.Token
	}
	var uses []use
	for _, f := range files {
		toks := scan(f)
		if hidesDoska(toks) {
			continue
		}
		for i, tk := range toks {
			if !isDoska(tk) || i > 0 && (toks[i-1].Type == token.SgDot || toks[i-1].Type == token.SgColon) {
				continue
			}
			path, next := pathAfter(toks, i+1)
			if len(path) == 0 {
				continue
			}
			if i > 0 && toks[i-1].Type == token.KwFunction || assigned(toks, next) {
				own[pathName(path)] = true
			}
			uses = append(uses, use{f.Name, path})
		}
	}
	for _, u := range uses {
		for n := range u.path {
			name := pathName(u.path[:n+1])
			if own[name] {
				break
			}
			group, ok := known[name]
			if !ok {
				at := u.path[n]
				e := &NameError{File: u.file, Line: at.Line, Column: at.Column, Name: doskaName + "." + clean(name)}
				near := nearest.Words(clean(name), sortedNames(known), 2)
				if len(near) == 0 {
					near = nearest.Words(clean(pathName(u.path)), sortedNames(known), 2)
				}
				for _, w := range near {
					e.Near = append(e.Near, doskaName+"."+w)
				}
				return e
			}
			if !group {
				break
			}
		}
	}
	return nil
}

func sortedNames(m map[string]bool) []string {
	var out []string
	for n, group := range m {
		if !group {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

func scan(f File) []*token.Token {
	s := scanner.New(f.Name, f.Source)
	var out []*token.Token
	for {
		tk := s.Scan()
		if tk == nil || tk.Type == token.EOF || tk.Type == token.INVALID || tk.Type == token.UNFINISHED {
			return out
		}
		out = append(out, tk)
	}
}

func isDoska(tk *token.Token) bool { return tk.Type == token.IDENT && string(tk.Lit) == doskaName }

// assigned: what ends before i is set, alone or in a list: doska.a, doska.b = f, g.
func assigned(toks []*token.Token, i int) bool {
	for i+1 < len(toks) && toks[i].Type == token.SgComma && toks[i+1].Type == token.IDENT {
		_, i = pathAfter(toks, i+2)
	}
	return i < len(toks) && toks[i].Type == token.SgAssign
}

// pathAfter reads .a.b and ["a"] from i on.
func pathAfter(toks []*token.Token, i int) (path []*token.Token, next int) {
	for i+1 < len(toks) {
		switch {
		case (toks[i].Type == token.SgDot || toks[i].Type == token.SgColon) && toks[i+1].Type == token.IDENT:
			path, i = append(path, toks[i+1]), i+2
		case toks[i].Type == token.SgOpenSquareBkt && toks[i+1].Type == token.STRING && i+2 < len(toks) && toks[i+2].Type == token.SgCloseSquareBkt:
			path, i = append(path, toks[i+1]), i+3
		default:
			return path, i
		}
	}
	return path, i
}

func pathName(path []*token.Token) string {
	var parts []string
	for _, tk := range path {
		s := string(tk.Lit)
		if tk.Type == token.STRING {
			s = s[1 : len(s)-1]
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ".")
}

// hidesDoska: the file has its own variable of this name, so its fields say nothing of the API. The usual
// "local doska = doska" is not one.
func hidesDoska(toks []*token.Token) bool {
	is := func(i int, t token.Type) bool { return i < len(toks) && toks[i].Type == t }
	for i, tk := range toks {
		stop, from := token.EOF, i+1
		switch tk.Type {
		case token.KwLocal:
			if is(i+1, token.IDENT) && isDoska(toks[i+1]) && is(i+2, token.SgAssign) && is(i+3, token.IDENT) && isDoska(toks[i+3]) {
				if _, next := pathAfter(toks, i+4); next == i+4 {
					continue
				}
			}
			if is(i+1, token.KwFunction) {
				from++
			}
			for from < len(toks) && (is(from, token.IDENT) || is(from, token.SgComma) || is(from, token.SgLess) || is(from, token.SgGreater)) {
				if isDoska(toks[from]) {
					return true
				}
				from++
			}
			continue
		case token.KwFunction:
			for from < len(toks) && !is(from, token.SgOpenBkt) {
				from++
			}
			stop = token.SgCloseBkt
		case token.KwFor:
			stop = token.KwIn
		case token.IDENT:
			if isDoska(tk) && is(i+1, token.SgAssign) && !(i > 0 && (is(i-1, token.KwLocal) || is(i-1, token.SgDot))) {
				return true
			}
			continue
		default:
			continue
		}
		for ; from < len(toks) && !is(from, stop) && !is(from, token.SgAssign); from++ {
			if isDoska(toks[from]) {
				return true
			}
		}
	}
	return false
}
