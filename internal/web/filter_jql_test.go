package web

import (
	"net/url"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"
)

func TestFilterJQLRefsAndQuoting(t *testing.T) {
	cases := []struct{ in, want string }{
		{"sprint=7", "sprint = 7"},
		{"sprint=Sprint+2", `sprint = "Sprint 2"`},
		{"fix_version=3", "fixVersion = 3"},
		{"fix_version=none", "fixVersion is empty"},
		{"assignee=agents", "assignee is not empty AND assignee != currentUser()"},
		{"tag=" + url.QueryEscape(`a\" OR x = "y`), `label = "a\\\" OR x = \"y"`},
	}
	for _, c := range cases {
		q, _ := url.ParseQuery(c.in)
		if got := filterJQL(q); got != c.want {
			t.Errorf("%s: got %q, want %q", c.in, got, c.want)
		}
	}
	// значение из адреса не закрывает строку: результат разбирается как одно условие
	q, _ := url.ParseQuery("tag=" + url.QueryEscape(`x\" OR project = "y`))
	toks, err := jql.LexJQL(filterJQL(q))
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	if len(toks) < 3 || toks[2].S != `x\" OR project = "y` {
		t.Fatalf("value escaped the string: %+v", toks)
	}
}
