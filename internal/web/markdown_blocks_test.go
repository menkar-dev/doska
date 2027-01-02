package web

import (
	"strings"
	"testing"
	"time"
)

func TestMarkdownLists(t *testing.T) {
	const deep = "<ul><li>a<ol><li>b<ul><li>c</li></ul></li><li>d</li></ol></li><li>e</li></ul>"
	cases := []struct{ name, in, want string }{
		{"two spaces", "- a\n  1. b\n    - c\n  2. d\n- e", deep},
		{"four spaces", "- a\n    1. b\n        - c\n    2. d\n- e", deep},
		{"tabs", "- a\n\t1. b\n\t\t- c\n\t2. d\n- e", deep},
		{"empty lines", "- a\n\n  1. b\n\n     - c\n\n  2. d\n\n- e", deep},
		{"one space is no level", "- a\n - b", "<ul><li>a</li><li>b</li></ul>"},
		{"the first item is indented", "  - a\n- b\n  - c", "<ul><li>a</li><li>b<ul><li>c</li></ul></li></ul>"},
		{"between two levels", "- a\n    - b\n  - c", "<ul><li>a<ul><li>b</li><li>c</li></ul></li></ul>"},
		{"start and written numbers", "3) a\n4) b\n\n9) c\n10) d", `<ol start="3"><li>a</li><li>b</li><li value="9">c</li><li>d</li></ol>`},
		{"starts again", "1. a\n2. b\n\n1. c\n2. d", `<ol><li>a</li><li>b</li><li value="1">c</li><li>d</li></ol>`},
		{"all ones", "1. a\n1. b\n\n1. c", "<ol><li>a</li><li>b</li><li>c</li></ol>"},
		{"from zero", "0. a\n1. b", `<ol start="0"><li>a</li><li>b</li></ol>`},
		{"text ends a list", "- a\nb", "<ul><li>a</li></ul><p>b</p>"},
		{"code keeps its own indent", "- a\n\n  ```\n  x\n    y\n  ```\n- b", "<ul><li>a<pre><code>x\n  y</code></pre></li><li>b</li></ul>"},
		{"unclosed code in a list", "- a\n  ```\n- b", "<ul><li>a<pre><code>- b</code></pre></li></ul>"},
		{"heading and quote in an item", "1. a\n   ## b\n   > c\n2. d", "<ol><li>a<h4>b</h4><blockquote><p>c</p></blockquote></li><li>d</li></ol>"},
		{"empty box", "- [ ]\n- [x]y", `<ul><li class="md-task"><input type="checkbox" disabled aria-label=""> </li><li>[x]y</li></ul>`},
		{"list in a quote", "> - a\n>   - b\n>\n> c", "<blockquote><ul><li>a<ul><li>b</li></ul></li></ul><p>c</p></blockquote>"},
		{"no space after the mark", ">a\n>\n>b", "<blockquote><p>a</p><p>b</p></blockquote>"},
		{"a lone mark", ">\n\na", "<p>&gt;</p><p>a</p>"},
	}
	for _, c := range cases {
		if got := string(renderMarkdown(c.in)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestMarkdownCheckboxLabel(t *testing.T) {
	refs := &mdRefs{checked: `"done"`, unchecked: "open"}
	got := string(renderMarkdownRefs("- [x] a\n- [ ] b", refs))
	want := `<ul><li class="md-task"><input type="checkbox" disabled checked aria-label="&#34;done&#34;"> a</li>` +
		`<li class="md-task"><input type="checkbox" disabled aria-label="open"> b</li></ul>`
	if got != want {
		t.Errorf("got %s", got)
	}
}

func TestEmphasis(t *testing.T) {
	for in, want := range map[string]string{
		"*a* _b_ ~~c~~ **d**":       "<em>a</em> <em>b</em> <del>c</del> <strong>d</strong>",
		"***a***, ***a* b**":        "<strong><em>a</em></strong>, <strong><em>a</em> b</strong>",
		"**a *b***":                 "<strong>a <em>b</em></strong>",
		"*a **b***":                 "<em>a <strong>b</strong></em>",
		"**_~~a~~_**":               "<strong><em><del>a</del></em></strong>",
		"*a _b* c_":                 "<em>a _b</em> c_",
		"*Привет*, _мир_!":          "<em>Привет</em>, <em>мир</em>!",
		"*a *b*":                    "*a <em>b</em>",
		"**a * b**":                 "<strong>a * b</strong>",
		"*a * b*":                   "<em>a * b</em>",
		"2**10 and 2**20":           "2**10 and 2**20",
		"**Im**portant":             "<strong>Im</strong>portant",
		"~~~a~~~ ****b**** ___c___": "~~~a~~~ ****b**** ___c___",
		"_a_.go, b_":                "_a_.go, b_",
		"/a/*.go, /b/*, c_d/_e_/f":  "/a/*.go, /b/*, c_d/_e_/f",
		"src/** and lib/**":         "src/** and lib/**",
		"g(**a), h(**b)":            "g(**a), h(**b)",
		"(*p).a = (*q).b":           "(*p).a = (*q).b",
		"":                          "",
	} {
		if got := emphasis(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

// The text is untrusted: time and page must grow with its length only.
func TestMarkdownLinear(t *testing.T) {
	const size = 64 << 10
	in := map[string]string{"wide table": "|" + strings.Repeat("a|", size/6) + "\n|" + strings.Repeat("-|", size/6) + "\n" + strings.Repeat("|\n", size/6)}
	for _, s := range []string{">", "> ", "> - ", "- ", "- > ", "1. ", "[ ] ", "*", "*a ", "a* ", "_a", "_a ", "a_ ", "**a ", "***a", "**a*b ", "~~a ", "*a _b ",
		"`", "`a", "[", "[a](", "![", "[a](http://x ", "|", "|a\n|-\n", "- a\n", "- a\n\n", ">\n", "> a\n", "```\n", "- ```\n", "#", "# ", "\n", "\t", " "} {
		in[s] = strings.Repeat(s, size/len(s))
		in["- a\n"+s] = "- a\n  " + in[s]
	}
	for name, step := range map[string]string{"stairs": "- a\n", "stairs of numbers": "1. a\n", "stairs of code": "- a\n```\n"} {
		var b strings.Builder
		for n := 0; b.Len() < size; n += 2 {
			b.WriteString(strings.Repeat(" ", n%400) + step)
		}
		in[name] = b.String()
	}
	for name, text := range in {
		start := time.Now()
		out := renderMarkdown(text)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%q: %v", name, d)
		}
		if len(out) > 40*size {
			t.Errorf("%q: %d bytes of the page", name, len(out))
		}
	}
}

// Every tag is known and closed in its order, whatever the marks.
func TestMarkdownBalanced(t *testing.T) {
	parts := []string{"*", "**", "***", "_", "~~", "`", "a", " ", "\n", "\n\n", "- ", "  - ", "1. ", "    ", "\t", "> ", ">", "[ ] ", "[x](https://x.test/_a_)", "|a|b|\n|-|-|\n", "```\n",
		"# ", "#12", "INF-1", "<b>", "\"", "&", "https://x.test/*a*", "![*a](/api/v1/attachments/1/raw)", "\uE0000\uE000"}
	refs := &mdRefs{
		key:    func(int64) (string, string, bool) { return "INF-12", "*a* <i>_b_</i>", true },
		prefix: func(p string) bool { return p == "INF" },
	}
	seed := uint32(1)
	for range 20000 {
		var b strings.Builder
		for range 12 {
			seed = seed*1664525 + 1013904223
			b.WriteString(parts[int(seed>>16)%len(parts)])
		}
		out := string(renderMarkdownRefs(b.String(), refs))
		if bad := unbalanced(out); bad != "" {
			t.Fatalf("%q: %s in\n%s", b.String(), bad, out)
		}
	}
}

func unbalanced(out string) string {
	known := map[string]bool{}
	for _, name := range strings.Fields("p br code pre a strong em del ul ol li h3 h4 h5 blockquote input img table thead tbody tr th td") {
		known[name] = true
	}
	var open []string
	for rest := out; ; {
		i := strings.IndexByte(rest, '<')
		if i < 0 {
			break
		}
		j := strings.IndexByte(rest[i:], '>')
		if j < 0 {
			return "an unfinished tag"
		}
		tag := rest[i+1 : i+j]
		rest = rest[i+j+1:]
		name, _, _ := strings.Cut(strings.TrimPrefix(tag, "/"), " ")
		switch {
		case !known[name] || strings.ContainsAny(tag, "<\uE000"):
			return "<" + tag + ">"
		case name == "br" || name == "input" || name == "img":
		case tag[0] != '/':
			open = append(open, name)
		case len(open) == 0 || open[len(open)-1] != name:
			return "<" + tag + "> out of order"
		default:
			open = open[:len(open)-1]
		}
	}
	if len(open) > 0 {
		return "unclosed " + strings.Join(open, " ")
	}
	return ""
}
