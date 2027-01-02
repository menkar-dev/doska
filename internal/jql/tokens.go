package jql

import "strings"

const (
	TokField    = "field"
	TokOperator = "operator"
	TokKeyword  = "keyword"
	TokValue    = "value"
	TokFunction = "function"
)

// Token is a part of a query to colour; positions are in runes from 0, [From, To).
type Token struct {
	Kind string `json:"kind"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// Tokens tells the parts of a query apart, an unfinished or wrong one too. Brackets, commas and words
// out of place are left out.
func Tokens(q string) []Token {
	out := []Token{}
	if len(q) > JqlMaxLen {
		return out
	}
	toks := scanSuggest([]rune(q))
	p := sPos{state: sField}
	for i, t := range toks {
		if n := len("is:"); p.state == sField && t.kind == jWord && len(t.s) > n && strings.EqualFold(t.s[:n], "is:") {
			out = append(out, Token{TokField, t.start, t.start + n}, Token{TokValue, t.start + n, t.end})
		} else if kind := p.kindOf(toks, i); kind != "" {
			out = append(out, Token{kind, t.start, t.end})
		}
		p.step(toks, i)
	}
	return out
}

// kindOf names token i by the state before it.
func (p *sPos) kindOf(toks []sTok, i int) string {
	t := toks[i]
	if t.kind == jOp {
		return TokOperator
	}
	if t.kind != jWord && t.kind != jStr {
		return ""
	}
	call := t.kind == jWord && i+1 < len(toks) && toks[i+1].kind == jLP
	empty := t.is("empty") || t.is("null")
	switch p.state {
	case sField:
		if t.is("not") || t.is("order") {
			return TokKeyword
		}
		return TokField
	case sOp:
		if t.is("in") || t.is("not") || t.is("is") {
			return TokOperator
		}
	case sNotKw:
		if t.is("in") {
			return TokOperator
		}
	case sIsKw, sIsNot:
		if empty {
			return TokKeyword
		}
		if p.state == sIsKw && t.is("not") {
			return TokOperator
		}
	case sIsFlag:
		return TokValue
	case sIn:
		// "assignee in agents" has no brackets
		if call || t.is("agents") && valuesOf(p.field) == "assignee" {
			return TokFunction
		}
	case sValue, sList:
		switch {
		case call:
			return TokFunction
		case t.is("and"), t.is("or"), t.is("order"), p.state == sValue && empty:
			return TokKeyword
		}
		return TokValue
	case sAfter:
		if t.is("and") || t.is("or") || t.is("order") {
			return TokKeyword
		}
	case sOrderBy:
		if t.is("by") {
			return TokKeyword
		}
	case sOrderField:
		return TokField
	case sOrderDir:
		if t.is("asc") || t.is("desc") {
			return TokKeyword
		}
	}
	return ""
}
