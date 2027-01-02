package jql

import (
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	// f field, o operator, k keyword, v value, c function, "." nothing
	for _, x := range [][2]string{
		{`project = web AND status != "In Progress"`,
			`fffffff.o.vvv.kkk.ffffff.oo.vvvvvvvvvvvvv`},
		{`assignee = currentUser() OR assignee in agents`,
			`ffffffff.o.ccccccccccc...kk.ffffffff.oo.cccccc`},
		{`type NOT IN (bug, 'a (b')`,
			`ffff.ooo.oo..vvv..vvvvvv.`},
		{`sprint in openSprints() and not (due is not empty)`,
			`ffffff.oo.ccccccccccc...kkk.kkk..fff.oo.ooo.kkkkk.`},
		{`due = empty or label in (empty)`,
			`fff.o.kkkkk.kk.fffff.oo..vvvvv.`},
		{`is: blocked and is:blocked`,
			`fff.vvvvvvv.kkk.fffvvvvvvv`},
		{`"Мой срок">=-3d order by priority desc, "Мой срок" ASC`,
			`ffffffffffoovvv.kkkkk.kk.ffffffff.kkkk..ffffffffff.kkk`},
		// unfinished and wrong
		{``, ``},
		{`status = `, `ffffff.o.`},
		{`status = "In Pro`, `ffffff.o.vvvvvvv`},
		{`status = and x`, `ffffff.o.kkk..`},
		{`status foo`, `ffffff....`},
		{`status == done`, `ffffff.oo.vvvv`},
		{`🙂 = <b>`, `f.o.ovo`},
	} {
		got := []byte(strings.Repeat(".", len([]rune(x[0]))))
		for _, k := range Tokens(x[0]) {
			for i := k.From; i < k.To; i++ {
				if got[i] != '.' {
					t.Errorf("%q: %d is marked twice", x[0], i)
				}
				got[i] = map[string]byte{TokField: 'f', TokOperator: 'o', TokKeyword: 'k', TokValue: 'v', TokFunction: 'c'}[k.Kind]
			}
		}
		if string(got) != x[1] {
			t.Errorf("%s\n%s got\n%s want", x[0], got, x[1])
		}
	}
	if n := len(Tokens(strings.Repeat("a ", JqlMaxLen))); n != 0 {
		t.Errorf("a query over the limit: %d tokens", n)
	}
}

// The colours and the compiler must split a query the same way.
func TestTokensSplitLikeCompiler(t *testing.T) {
	for _, q := range []string{
		`project = web AND status != "In Progress" ORDER BY priority DESC, updated`,
		`a>=1 b<=2 c!~d e~'f\'g' h in(i,j)k=currentUser()`,
		`is:blocked and"срок">-3d or x="\\" `,
		`a!=b=c<d>e~f`,
	} {
		lex, err := LexJQL(q)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		scan := scanSuggest([]rune(q))
		if len(lex)-1 != len(scan) {
			t.Fatalf("%q: %d and %d tokens", q, len(lex)-1, len(scan))
		}
		for i, s := range scan {
			if l := lex[i]; l.kind != s.kind || l.S != s.s || l.pos-1 != s.start || l.end != s.end {
				t.Errorf("%q: %+v and %+v", q, l, s)
			}
		}
	}
}
