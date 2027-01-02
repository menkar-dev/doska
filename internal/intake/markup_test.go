package intake

import (
	"strings"
	"testing"
	"time"
)

func TestFromJira(t *testing.T) {
	for _, c := range [][2]string{
		{"h1. Title\r\nh3. Small", "# Title\n### Small"},
		{"* one\n** two\n# first\n#* mixed\n- dash", "- one\n  - two\n1. first\n  - mixed\n- dash"},
		{"*bold* and _italic_, *two words*.", "**bold** and italic, **two words**."},
		{"snake_case_name 2*3*4 a * b * c ----", "snake_case_name 2*3*4 a * b * c ----"},
		{"*_both_*", "**both**"},
		{`\*not bold\*`, `\*not bold\*`},
		{`\*one is enough* \*\*a\*\* \_b\_ \~\~c\~\~`, `\*one is enough\* \*\*a\*\* \_b\_ \~\~c\~\~`},
		{`foo\_bar\_baz \*note 2 \* 3 \* 4 \*.go \*.ts (\*) {{a\*b\*}}`, "foo_bar_baz *note 2 * 3 * 4 *.go *.ts (*) `a\\*b\\*`"},
		{`[\*a\*|https://example.org] *\_b\_*`, `[*a*](https://example.org) **\_b\_**`},
		{"[docs|https://example.org/a_b] [https://example.org/x_y_] [~jdoe]", "[docs](https://example.org/a_b) https://example.org/x_y_ @jdoe"},
		{"[x|javascript:alert(1)] [^file.txt] [plain] [a|mailto:a@example.org]", "[x|javascript:alert(1)] [^file.txt] [plain] [a|mailto:a@example.org]"},
		{"[wiki|https://example.org/(a)]", "[wiki](https://example.org/(a%29)"},
		{"{{mono *x*}} {color:red}red{color}", "`mono *x*` red"},
		{"bq. said\n{quote}\nline *a*\n\nline b\n{quote}\nafter", "> said\n> line **a**\n\n> line b\nafter"},
		{"{code:java}\n*a* #1 [b]\n  {noformat}\n{code}\ntail", "```\n*a* #1 [b]\n  {noformat}\n```\ntail"},
		{"before {noformat}x_y_{noformat} after", "before\n```\nx_y_\n```\nafter"},
		{"{code}open *b*", "{code}open **b**"},
		{"{quote}open", "{quote}open"},
		{"{panel:title=x}\n??cite?? +u+ -s-", "{panel:title=x}\n??cite?? +u+ -s-"},
		{"```\nnot a fence", "\u2060```\nnot a fence"},
		{"{color:blue}https://example.org{color}", "https://example.org"},
		{"*https://example.org*", "**[https://example.org](https://example.org)**"},
		{"*see https://example.org*", "**see [https://example.org](https://example.org)**"},
		{"_https://example.org_ +https://example.org/y+", "https://example.org +https://example.org/y+"},
		{"https://example.org/a*b_c/{id}+d?x=1_ end", "https://example.org/a*b_c/{id}+d?x=1_ end"},
		{"__init__ and a**b**", "__init__ and a**b**"},
		{"||Name||Note||\n|a|[b|https://example.org]|\n|longer name|{{x|y}}|",
			"| Name | Note |\n|---|---|\n| a | [b](https://example.org) |\n| longer name | `x\\|y` |"},
		{"before\n||A||B|\r\n|*1*| |\r\nafter | it", "before\n| A | B |\n|---|---|\n| **1** |  |\n\nafter | it"},
		{"|1|2|\n|3|4|\n\nafter", "|  |  |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n\nafter"},
		{"{quote}\n||A||\n|1|\nb\n{quote}\nc", "> | A |\n> |---|\n> | 1 |\n>\n> b\nc"},
		{"||A||\n|a\\|b \\\\|\nbq. x | y", "| A |\n|---|\n| a\\|b \\\\ |\n\n> x | y"},
		// what Markdown cannot hold
		{"||A||B||\n|1|", "```\n| A | B |\n|---|---|\n| 1 |\n```"},
		{"||A|1|\n||B|2|", "```\n| A | 1 |\n| B | 2 |\n|---|---|\n```"},
		{"|a|b\nmore|", "```\n| a | b |\n```\nmore|"},
		{"||A||B||\n|x ` y|1|\n|z ` w|2|", "```\n| A     | B |\n|-------|---|\n| x ` y | 1 |\n| z ` w | 2 |\n```"},
	} {
		got := FromJira(c[0])
		if got != c[1] {
			t.Errorf("%q:\n%q\nнужно\n%q", c[0], got, c[1])
		}
	}
}

func TestNeutralize(t *testing.T) {
	for _, c := range [][2]string{
		{"#12 (#3) '#4 see,#5", "#\u206012 (#\u20603) '#\u20604 see,#\u20605"},
		{"a#1 http://example.org/#2 ?q=#3 `#4` # heading", "a#1 http://example.org/#2 ?q=#3 `#4` # heading"},
		{"@jdoe (@x) a@example.org http://example.org/@y", "@\u2060jdoe (@\u2060x) a@example.org http://example.org/@y"},
		{"``` \n#1 @a\n```\n#2", "``` \n#1 @a\n```\n#\u20602"},
		{"` #1", "` #\u20601"},
		{"`` #1", "`` #\u20601"},
	} {
		if got := Neutralize(c[0]); got != c[1] {
			t.Errorf("%q: %q, нужно %q", c[0], got, c[1])
		}
	}
}

func TestRewriteKeys(t *testing.T) {
	to := func(k string) string {
		if k == "ABC-1" {
			return "XYZ-7"
		}
		return JoinKey(k)
	}
	for _, c := range [][2]string{
		{"see ABC-1, (ABC-1) and DEF-2.", "see XYZ-7, (XYZ-7) and DEF-\u20602."},
		{"`ABC-1` [ABC-1](https://example.org/ABC-1) https://example.org/browse/ABC-1", "`ABC-1` [ABC-1](https://example.org/ABC-1) https://example.org/browse/ABC-1"},
		{"```\nABC-1\n```\nABC-1", "```\nABC-1\n```\nXYZ-7"},
		{"xABC-1 ABC-1x ABC-1-2 v1.ABC-1 A-1 [ABC-1] ABC-", "xABC-1 ABC-1x ABC-1-2 v1.ABC-1 A-1 [XYZ-7] ABC-"},
	} {
		if got := RewriteKeys(c[0], to); got != c[1] {
			t.Errorf("%q: %q, нужно %q", c[0], got, c[1])
		}
	}
}

// hostile text must not cost quadratic time
func TestMarkupLinear(t *testing.T) {
	for _, s := range []string{"[", "]", "[[a|", "{{", "{code", "{code}", "{quote}", "{noformat:", "*", "_a", "*a ", "`", "#1 ", "\\", "|", "||a", "{color:", "h", "http://", "|x|\n", "# ", "> ", "[ABC-1](", "AB-1 ", "ABCDEFGH", "[a](http://x "} {
		text := strings.Repeat(s, MaxCell/len(s))
		if s == "{{" {
			// a distant "}}" must not be searched for again by every "{{"
			sub := text + "`}}"
			start := time.Now()
			FromJira(sub)
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("«{{…`}}»: %v", d)
			}
		}
		start := time.Now()
		RewriteKeys(Neutralize(FromJira(text)), JoinKey)
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%q: %v", s, d)
		}
	}
}

func TestConvertContent(t *testing.T) {
	csv := "Summary,Issue key,Issue id,Comment,Comment,Outward issue link (Blocks),Inward issue link (Cloners),Fix Version/s,Fix Version/s,Sprint,Attachment\n" +
		"A,ZED-1,1,02/Jan/26 10:00;ann;later; with semicolons,loose text; here,zed-2,ZED-3,1.0,2.0,Sprint 7,01/Jan/26 10:00;ann;a.png;https://example.org/a.png\n"
	tb, err := Read([]byte(csv), ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := Guess(tb.Header)
	if g := SuggestDates(DateValues(tb, m)); g.Format != "dd/MMM/yy" {
		t.Fatalf("%+v", g)
	}
	it := Convert(tb, m, "dd/MMM/yy", time.UTC, TextJira).Items[0]
	if len(it.Comments) != 2 || it.Comments[0].Author != "ann" || it.Comments[0].Text != "later; with semicolons" || it.Comments[0].At == nil ||
		!it.Comments[1].Whole || it.Comments[1].Text != "loose text; here" {
		t.Errorf("%+v", it.Comments)
	}
	if len(it.Links) != 2 || it.Links[0] != (Link{"Blocks", true, "ZED-2"}) || it.Links[1] != (Link{"Cloners", false, "ZED-3"}) {
		t.Errorf("%+v", it.Links)
	}
	if strings.Join(it.Versions, ",") != "1.0,2.0" || it.Sprints[0] != "Sprint 7" || it.Attached[0] != "a.png" {
		t.Errorf("%+v", it)
	}
}
