package web

import (
	"regexp"
	"strings"
	"testing"
)

func TestMarkdownTable(t *testing.T) {
	const h = "<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody>"
	cases := []struct{ name, in, want string }{
		{"plain", "| A | B |\n|---|---|\n| 1 | **2** |", h + "<tr><td>1</td><td><strong>2</strong></td></tr></tbody></table>"},
		{"no outer pipes, text around", "до\nA | B\n--- | ---\n1 | 2\n\nпосле", "<p>до</p>" + h + "<tr><td>1</td><td>2</td></tr></tbody></table><p>после</p>"},
		{"alignment", "|A|B|C|\n|:--|--:|:-:|\n|1|2|3|", `<table><thead><tr><th>A</th><th class="right">B</th><th class="center">C</th></tr></thead><tbody><tr><td>1</td><td class="right">2</td><td class="center">3</td></tr></tbody></table>`},
		{"pipe in code and escaped", "|A|B|\n|-|-|\n|`x|y`|p\\|q|", h + "<tr><td><code>x|y</code></td><td>p|q</td></tr></tbody></table>"},
		{"short, long and empty cells", "|A|B|\n|-|-|\n|1|\n|1|2|3|\n||2|", h + "<tr><td>1</td><td></td></tr><tr><td>1</td><td>2 | 3</td></tr><tr><td></td><td>2</td></tr></tbody></table>"},
		{"head only", "|A|B|\n|-|-|", h + "</tbody></table>"},
		{"html is escaped", "|A|B|\n|-|-|\n|<b>x</b>|2|", h + "<tr><td>&lt;b&gt;x&lt;/b&gt;</td><td>2</td></tr></tbody></table>"},
		{"different width is text", "|A|B|\n|-|", "<p>|A|B|<br>|-|</p>"},
		{"a pipe is not a table", "a | b\nc | d", "<p>a | b<br>c | d</p>"},
		{"a line under text is not a table", "a | b\n---", "<p>a | b<br>---</p>"},
		{"inside a code block", "```\n|A|B|\n|-|-|\n```", "<pre><code>|A|B|\n|-|-|</code></pre>"},
	}
	for _, c := range cases {
		if got := string(renderMarkdown(c.in)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestMarkdownTable_linksAndCRLF(t *testing.T) {
	out := string(renderMarkdown("|A|B|\r\n|-|-|\r\n|[x](https://example.com/a)|2|\r\n- item"))
	for _, want := range []string{`<td><a href="https://example.com/a"`, "</tbody></table><ul><li>item</li></ul>"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
}

// a rendered link inside another address must not open up within its href
func TestMarkdownNestedLinkStaysOutOfHref(t *testing.T) {
	for _, in := range []string{
		"[a](https://x.test/[b](https://y.test/z))",
		"https://x.test/[b](https://y.test/z)",
		"https://x.test/`code`",
		"[a](https://x.test/`code`)",
	} {
		got := string(renderMarkdown(in))
		for _, tag := range regexp.MustCompile(`<a [^>]*>`).FindAllString(got, -1) {
			if strings.Count(tag, "<") != 1 || strings.Count(tag, "href=") != 1 {
				t.Errorf("%s: %s", in, got)
			}
		}
		if strings.Contains(got, `href="https://x.test/<`) || strings.Contains(got, "\uE000") {
			t.Errorf("%s: %s", in, got)
		}
	}
}
