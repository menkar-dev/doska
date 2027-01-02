package emphasis

import "testing"

func TestHTML(t *testing.T) {
	for in, want := range map[string]string{
		"*a* _b_ ~~c~~ **d**":             "<em>a</em> <em>b</em> <del>c</del> <strong>d</strong>",
		"***a***, ***a* b**":              "<strong><em>a</em></strong>, <strong><em>a</em> b</strong>",
		"**a *b***":                       "<strong>a <em>b</em></strong>",
		"*a **b***":                       "<em>a <strong>b</strong></em>",
		"**_~~a~~_**":                     "<strong><em><del>a</del></em></strong>",
		"*a _b* c_":                       "<em>a _b</em> c_",
		"*Привет*, _мир_!":                "<em>Привет</em>, <em>мир</em>!",
		"*a *b*":                          "*a <em>b</em>",
		"**a * b**":                       "<strong>a * b</strong>",
		"*a * b*":                         "<em>a * b</em>",
		"2**10 and 2**20":                 "2**10 and 2**20",
		"**Im**portant":                   "<strong>Im</strong>portant",
		"~~~a~~~ ****b**** ___c___":       "~~~a~~~ ****b**** ___c___",
		"_a_.go, b_":                      "_a_.go, b_",
		"/a/*.go, /b/*, c_d/_e_/f":        "/a/*.go, /b/*, c_d/_e_/f",
		"src/** and lib/**":               "src/** and lib/**",
		"g(**a), h(**b)":                  "g(**a), h(**b)",
		"(*p).a = (*q).b":                 "(*p).a = (*q).b",
		`\*a\* \_b\_ \*\*c\*\* \~\~d\~\~`: "*a* _b_ **c** ~~d~~",
		`\*\_a\_\*, *\_b\_*`:              "*_a_*, <em>_b_</em>",
		`*a \*b\* c*`:                     "<em>a *b* c</em>",
		`C:\_build and C:\_cache, dir\*.go and lib\*.go, D:\tmp\_old\*`: `C:\_build and C:\_cache, dir\*.go and lib\*.go, D:\tmp\_old\*`,
		`\_\w+ and \w+\_, \*\.\*, a\_b\_c, \*one`:                       `\_\w+ and \w+\_, \*\.\*, a\_b\_c, \*one`,
		"": "",
	} {
		if got := HTML(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestEscape(t *testing.T) {
	all := func(s string) (marks []Mark) {
		for i := range s {
			if isMark(s[i]) {
				marks = append(marks, Mark{i, true})
			}
		}
		return marks
	}
	// what is escaped comes out of the page as it was
	for _, s := range []string{"*a*", "**a** _b_", "***a***", "*_a_*", "2*3*4", "*a", "a_b_c", "(*) x (*)", "*.go *.ts", "~~a~~ ~b~", "*a *b*", "`x`*a*", "*a*`x`"} {
		if got := HTML(Escape(s, all(s))); got != s {
			t.Errorf("%s: %s, stored as %s", s, got, Escape(s, all(s)))
		}
	}
	if got := Escape("*a*", []Mark{{0, false}, {2, false}}); got != "*a*" {
		t.Errorf("nobody escaped it: %s", got)
	}
}
