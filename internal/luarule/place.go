package luarule

import (
	"github.com/arnodel/golua/scanner"
	"github.com/arnodel/golua/token"
)

// Place finds the line of a word inside the table of a call: path is {"need", "tests"} for need = { tests = ... }. A word
// that is not written there, as in a table built by a function, gives the line of the call.
func Place(f File, call int, path ...string) int {
	var toks []*token.Token
	for s := scanner.New(f.Name, f.Source); ; {
		tk := s.Scan()
		if tk == nil || tk.Type == token.EOF || tk.Type == token.INVALID || tk.Type == token.UNFINISHED {
			break
		}
		if tk.Line >= call {
			toks = append(toks, tk)
		}
	}
	line, i := call, 0
	open := func() bool {
		for ; i < len(toks); i++ {
			if toks[i].Type == token.SgOpenBrace {
				i++
				return true
			}
		}
		return false
	}
	if !open() {
		return line
	}
	for n, word := range path {
		found := false
		for depth := 0; i+1 < len(toks) && depth >= 0; i++ {
			switch t := toks[i]; {
			case t.Type == token.SgOpenBrace:
				depth++
			case t.Type == token.SgCloseBrace:
				depth--
			case depth == 0 && t.Type == token.IDENT && string(t.Lit) == word && toks[i+1].Type == token.SgAssign:
				line, found = t.Line, true
			}
			if found {
				i += 2
				break
			}
		}
		if !found || n < len(path)-1 && !(i < len(toks) && toks[i].Type == token.SgOpenBrace && open()) {
			break
		}
	}
	return line
}
