package web

import (
	"os"
	"strings"
	"testing"
)

// Invented issue texts. The golden file keeps how each looks, so its diff shows what a change does to old issues.
// Update: UPDATE_GOLDEN=1 go test ./internal/web -run TestMarkdownSamples.
var markdownSamples = []struct{ name, src string }{
	{"plain report", "The lamp of the north stand is dark since Monday.\nAsked the clinic, no answer yet.\n\nSee INF-12 and #12, photo: ![lamp.png](/api/v1/attachments/7/raw)"},
	{"headings and a flat list", "## Why\n\nThe stand is dark.\n\n## What to do\n- buy a lamp\n- replace it\n- close INF-12\n\nDone when the light is on."},
	{"list right after text", "Steps:\n1. open\n2. look\nThat is all."},
	{"nested by two spaces", "- stand\n  - lamp\n    - bulb\n    - wire\n  - cable\n- shop"},
	{"nested by four spaces", "- stand\n    - lamp\n        - bulb\n    - cable\n- shop"},
	{"nested by tabs", "- stand\n\t- lamp\n\t\t- bulb\n\t- cable\n- shop"},
	{"mixed nesting", "1. Merge the letters\n   - one line per pet\n   - never two a day\n     1. check\n     2. send\n2. Call the owner\n   * at noon"},
	{"bullets not indented under numbers", "1. Open\n- the door\n- the window\n2. Close"},
	{"numbers with empty lines", "1. Open the page\n\n2. Press the button\n\n3. Look at the result"},
	{"numbers around a paragraph", "1. Open the page\n\nIt takes a minute.\n\n2. Press the button\n3. Look"},
	{"numbers around indented code", "1. Start:\n\n   ```\n   make run\n   ```\n\n2. Look at http://example.com/a_b_c\n3. Stop"},
	{"all ones", "1. a\n1. b\n\n1. c"},
	{"from the third", "3. third\n4. fourth\n7. seventh"},
	{"a year is not a number of a list", "2031. The year of the fair"},
	{"bullets with empty lines", "- one\n\n- two\n\n\n- three"},
	{"continued item", "- a long item\n  goes on here\n\n  and has a second paragraph\n- next\nafter the list"},
	{"checkboxes", "- [ ] buy a lamp\n- [x] find the **shop**\n  - [X] call INF-12\n- [x](https://example.com) is a link\n- [y] is text"},
	{"numbered checkboxes", "1. [x] first\n2. [ ] second"},
	{"italic and struck", "*one* and _two_, ~~three~~, **bold with *italic* inside**, ***both***, (*a*), \"_b_\"."},
	{"stars that are not marks", "2*3*4, a * b * c, price* and cost*, SELECT *, count(*) FROM t, (*) note (*)"},
	{"globs and cron", "src/*.go and lib/*.go, **/*.go and **/*.ts, *.a *.b, a/**/b/**/c, */5 * * * *, doska-*-web-*"},
	{"underscores that are not marks", "snake_case_name, __init__ and __main__, _test.go, /opt/_next_/static, _a_.go, $_GET and $_POST, user_ and _id"},
	{"underscores at the edges of names", "_id and user_, (_id, name_)"},
	{"backslashes", `C:\_build and C:\_cache, dir\*.go and lib\*.go, \_\w+ and \w+\_, \*\.\*`},
	{"escaped marks", `\*one\* and \_two\_, \~\~three\~\~, \*\*four\*\*, \*five`},
	{"marks beside addresses", "**see https://example.com/a**, *https://example.com*, https://example.com/*, *#12*"},
	{"arguments", "def f(*args, **kwargs), g(**kwargs, **opts), char *a, char *b"},
	{"bold as before", "**bold**, a**b**c, **INF-12**, **see https://example.com/x y**, ** loose **"},
	{"unclosed marks", "*one _two ~~three **four `five [six](https://example.com"},
	{"marks in code", "`*a* _b_ ~~c~~` and `**d**`"},
	{"marks in links", "[a *b* c](https://example.com/_a_/*b*) https://example.com/_x_/*y*/~~z~~ *[label](https://example.com)*"},
	{"one line quote", "> said the owner\nno"},
	{"long quote", "> first line\n> second line with *italic*\n>\n> second paragraph\n> - one\n> - two\n>   - three\n\nanswer"},
	{"quote in a quote", "> > asked\n>\n> answered"},
	{"quote with code and a table", "> ```\n> a > b\n> ```\n> | A | B |\n> |---|---|\n> | 1 | INF-12 |"},
	{"more than", "> 90 % of pets\n\n>90 is fine\n>= 5\n\n- > 90 % of pets"},
	{"comparison after a quote", "> the limit\n>= 5 is fine\n\n>>> import os\n>>> os.name"},
	{"table and code in a list", "- result:\n\n  | Pet | Due |\n  |---|---|\n  | Murka | #12 |\n\n- log:\n  ```\n  - not an item\n  ```\n- end"},
	{"table between lists", "- a\n\n| A | B |\n|:-:|--:|\n| *1* | `x|y` |\n- b"},
	{"code of a list", "```\n- a\n  - b\n> c\n*d*\n```"},
	{"html", "<b>x</b>\n- <i>y</i>\n  - <script>alert(1)</script>\n> <img src=x onerror=alert(1)>\n\n*<u>z</u>*"},
	{"rule of dashes", "above\n---\n* * *\nbelow"},
	{"from Jira", "- one\n  - two\n    - three\n1. first\n1. second\n  - mixed\n\n> said\n> more"},
}

func TestMarkdownSamples(t *testing.T) {
	refs := &mdRefs{
		key:     func(id int64) (string, string, bool) { return "INF-12", "Dark lamp", id == 12 },
		prefix:  func(p string) bool { return p == "INF" },
		checked: "Done", unchecked: "Not done",
	}
	// a line per block, so the diff is readable
	lines := strings.NewReplacer("<ul", "\n<ul", "<ol", "\n<ol", "<li", "\n<li", "</ul>", "\n</ul>", "</ol>", "\n</ol>", "<p>", "\n<p>",
		"<blockquote>", "\n<blockquote>", "</blockquote>", "\n</blockquote>", "<pre>", "\n<pre>", "<table>", "\n<table>", "<tr>", "\n<tr>", "<h", "\n<h")
	var b strings.Builder
	for _, s := range markdownSamples {
		b.WriteString("===== " + s.name + "\n" + s.src + "\n-----" + lines.Replace("\n" + string(renderMarkdownRefs(s.src, refs)))[1:] + "\n\n")
	}
	const file = "testdata/golden_markdown.txt"
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got, was := strings.Split(b.String(), "===== "), strings.Split(string(want), "===== ")
	if len(got) != len(was) {
		t.Errorf("%d samples, %d in the golden file", len(got)-1, len(was)-1)
	}
	for i := range min(len(got), len(was)) {
		if got[i] != was[i] {
			t.Errorf("got:\n%s\nwant:\n%s", got[i], was[i])
		}
	}
}
