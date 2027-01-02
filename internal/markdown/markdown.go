// Package markdown knows the blocks of a text: paragraphs, lists, quotes, tables and code. The page is drawn by it, and
// mentions are looked for by it, so both agree on what is code.
package markdown

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

// CodeSpan is code inside a line.
var CodeSpan = regexp.MustCompile("`([^`]+)`")

var reTableSep = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)

type Options struct {
	// Inline turns the text of one line or cell into HTML. It gets the text as written and must escape it.
	Inline func(string) string
	// names of the checkboxes for screen readers
	Checked, Unchecked string
}

func HTML(src string, opt Options) string {
	w := writer{opt: opt}
	var lines []line
	for _, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		lines = append(lines, newLine(raw))
	}
	w.blocks(lines, 0, false)
	return w.b.String()
}

// WithoutCode returns the text outside code, each line or cell on its own line.
func WithoutCode(src string) string {
	var b strings.Builder
	HTML(src, Options{Inline: func(s string) string {
		b.WriteString(CodeSpan.ReplaceAllString(s, " ") + "\n")
		return ""
	}})
	return b.String()
}

// A table needs a header and a separator row with the same number of cells.
func isTableHead(head, next string) bool {
	return strings.Contains(head, "|") && strings.Contains(next, "|") && reTableSep.MatchString(next) &&
		len(tableCells(head)) == len(tableCells(next))
}

// "|" inside `code` or after a backslash does not split a cell.
func tableCells(row string) []string {
	row = strings.TrimPrefix(strings.TrimSpace(row), "|")
	var cells []string
	var cell strings.Builder
	for i := 0; i < len(row); i++ {
		switch {
		case row[i] == '\\' && i+1 < len(row) && row[i+1] == '|':
			i++
			cell.WriteByte('|')
		case row[i] == '`':
			end := strings.IndexByte(row[i+1:], '`')
			if end < 0 {
				cell.WriteByte('`')
				continue
			}
			cell.WriteString(strings.ReplaceAll(row[i:i+end+2], `\|`, "|"))
			i += end + 1
		case row[i] == '|':
			cells = append(cells, strings.TrimSpace(cell.String()))
			cell.Reset()
		default:
			cell.WriteByte(row[i])
		}
	}
	if last := strings.TrimSpace(cell.String()); last != "" || len(cells) == 0 {
		cells = append(cells, last)
	}
	return cells
}

// Returns the number of the table's last line.
func (w *writer) table(lines []line, i int) int {
	b := &w.b
	head, sep := tableCells(lines[i].t), tableCells(lines[i+1].t)
	class := make([]string, len(head))
	for n, s := range sep {
		if strings.HasSuffix(s, ":") {
			class[n] = ` class="right"`
			if strings.HasPrefix(s, ":") {
				class[n] = ` class="center"`
			}
		}
	}
	row := func(tag string, cells []string) {
		b.WriteString("<tr>")
		for n := range head {
			text := ""
			if n < len(cells) {
				text = w.opt.Inline(cells[n])
			} else if w.padded++; w.padded > maxPadded {
				b.WriteString("<" + tag + ` colspan="` + strconv.Itoa(len(head)-n) + `"></` + tag + ">")
				break
			}
			b.WriteString("<" + tag + class[n] + ">" + text + "</" + tag + ">")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("<table><thead>")
	row("th", head)
	b.WriteString("</thead><tbody>")
	i += 2
	for ; i < len(lines); i++ {
		t := lines[i].t
		if !strings.Contains(t, "|") || isFence(t) {
			break
		}
		cells := tableCells(t)
		if len(cells) > len(head) { // extra cells go into the last one, nothing is lost
			cells = append(cells[:len(head)-1:len(head)-1], strings.Join(cells[len(head)-1:], " | "))
		}
		row("td", cells)
	}
	b.WriteString("</tbody></table>")
	return i - 1
}

// Each level reads its lines once more, so the limit keeps the time linear. Deeper items join the last list,
// a deeper ">" stays text.
const maxDepth = 12

// Cells added to short rows of all tables of a text. After that one wide cell ends a row, or a small text would
// make a huge page.
const maxPadded = 1000

type writer struct {
	b      strings.Builder
	opt    Options
	padded int
}

type line struct {
	raw, t string // t is trimmed
	indent int    // in columns, a tab goes to the next multiple of four
}

func newLine(raw string) line {
	l := line{raw: raw, t: strings.TrimSpace(raw)}
	for i := 0; i < len(raw) && (raw[i] == ' ' || raw[i] == '\t'); i++ {
		l.indent = nextCol(l.indent, raw[i])
	}
	return l
}

func nextCol(col int, c byte) int {
	if c == '\t' {
		return col + 4 - col%4
	}
	return col + 1
}

// The raw line without the first n columns of its indent.
func (l line) cut(n int) string {
	i := 0
	for col := 0; i < len(l.raw) && (l.raw[i] == ' ' || l.raw[i] == '\t'); i++ {
		if col = nextCol(col, l.raw[i]); col > n {
			break
		}
	}
	return l.raw[i:]
}

func isFence(t string) bool { return strings.HasPrefix(t, "```") }

// The number of the line after the block; an unclosed one goes to the end.
func fenceEnd(lines []line, i int) int {
	for i++; i < len(lines); i++ {
		if isFence(lines[i].t) {
			return i + 1
		}
	}
	return i
}

// The first line of an item is always text, and its first paragraph goes without <p>.
func (w *writer) blocks(lines []line, depth int, item bool) {
	var para []string
	bare := item
	flush := func() {
		switch text := strings.Join(para, "<br>"); {
		case text == "":
		case bare:
			w.b.WriteString(text)
		default:
			w.b.WriteString("<p>" + text + "</p>")
		}
		para, bare = nil, false
	}
	for i := 0; i < len(lines); i++ {
		t := lines[i].t
		switch {
		case t == "":
			flush()
		case item && i == 0:
			para = append(para, w.opt.Inline(t))
		case isFence(t):
			flush()
			end := fenceEnd(lines, i)
			var code []string
			for _, l := range lines[i+1 : end] {
				code = append(code, l.cut(lines[i].indent))
			}
			if n := len(code); n > 0 && isFence(lines[end-1].t) {
				code = code[:n-1]
			}
			w.b.WriteString("<pre><code>" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>")
			i = end - 1
		case startsTable(lines, i):
			flush()
			i = w.table(lines, i)
		case t[0] == '#' && strings.HasPrefix(strings.TrimLeft(t, "#"), " "):
			flush()
			level := len(t) - len(strings.TrimLeft(t, "#"))
			if level > 3 {
				level = 3
			}
			h := string(rune('3' + level - 1)) // # becomes h3, the text sits inside the issue page
			w.b.WriteString("<h" + h + ">" + w.opt.Inline(strings.TrimSpace(strings.TrimLeft(t, "#"))) + "</h" + h + ">")
		case listItem(t).kind != "":
			flush()
			i = w.list(lines, i, depth)
		case depth < maxDepth && startsQuote(lines, i):
			flush()
			i = w.quote(lines, i, depth)
		default:
			para = append(para, w.opt.Inline(t))
		}
	}
	flush()
}

func startsTable(lines []line, i int) bool {
	return i+1 < len(lines) && isTableHead(lines[i].t, lines[i+1].t)
}

// ">5" and ">= 5" are comparisons, no quote.
func isQuote(t string) bool {
	return t == ">" || len(t) > 1 && t[0] == '>' && t[1] != '=' && (t[1] < '0' || t[1] > '9')
}

// ">>> " begins a line of a Python session. An empty ">" begins a quote only when the quote goes on.
func startsQuote(lines []line, i int) bool {
	t := lines[i].t
	if t == ">" {
		return i+1 < len(lines) && isQuote(lines[i+1].t)
	}
	return isQuote(t) && !strings.HasPrefix(t, ">>> ")
}

// Returns the number of the quote's last line.
func (w *writer) quote(lines []line, i, depth int) int {
	var inner []line
	for ; i < len(lines) && isQuote(lines[i].t); i++ {
		inner = append(inner, newLine(strings.TrimPrefix(lines[i].t[1:], " ")))
	}
	w.b.WriteString("<blockquote>")
	w.blocks(inner, depth+1, false)
	w.b.WriteString("</blockquote>")
	return i - 1
}

type listEntry struct {
	kind string // ul, ol or "" when the line is no item
	num  int
	text string
}

// More than three digits are a year or an amount, not the number of an item.
func listItem(t string) listEntry {
	n := 0
	for n < len(t) && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	it := listEntry{kind: "ol"}
	switch {
	case n == 0 && t != "" && (t[0] == '-' || t[0] == '*'):
		it.kind = "ul"
	case n >= 1 && n <= 3 && n < len(t) && (t[n] == '.' || t[n] == ')'):
		it.num, _ = strconv.Atoi(t[:n])
	default:
		return listEntry{}
	}
	if n+1 >= len(t) || t[n+1] != ' ' && t[n+1] != '\t' {
		return listEntry{}
	}
	it.text = strings.TrimSpace(t[n+1:])
	return it
}

// Returns the number of the list's last line. Empty lines do not end a list, an item of the other kind does.
func (w *writer) list(lines []line, i, depth int) int {
	first := listItem(lines[i].t)
	w.b.WriteString("<" + first.kind)
	if first.kind == "ol" && first.num != 1 {
		w.b.WriteString(` start="` + strconv.Itoa(first.num) + `"`)
	}
	w.b.WriteString(">")
	end, shown, written := i, first.num-1, first.num
	for next := i; next < len(lines); {
		it := listItem(lines[next].t)
		if it.kind != first.kind || next > i && startsTable(lines, next) {
			break
		}
		attr := ""
		if it.kind == "ol" {
			// "1. 1. 1." counts by itself, any other number is shown as written
			if shown++; it.num != shown && it.num != written {
				attr, shown = ` value="`+strconv.Itoa(it.num)+`"`, it.num
			}
			written = it.num
		}
		end = itemEnd(lines, next, depth)
		w.item(append([]line{{t: it.text}}, lines[next+1:end]...), attr, depth)
		for next = end; next < len(lines) && lines[next].t == ""; next++ {
		}
	}
	w.b.WriteString("</" + first.kind + ">")
	return end - 1
}

// What is indented by two columns or more belongs to the item.
func itemEnd(lines []line, i, depth int) int {
	inside := lines[i].indent + 2
	end := i + 1
	for j := end; j < len(lines); {
		t := lines[j].t
		if t == "" {
			j++
			continue
		}
		if lines[j].indent < inside || depth >= maxDepth && listItem(t).kind != "" {
			break
		}
		if isFence(t) {
			j = fenceEnd(lines, j)
		} else {
			j++
		}
		end = j
	}
	return end
}

// lines[0] holds only the text of the first line.
func (w *writer) item(lines []line, attr string, depth int) {
	t := lines[0].t
	if strings.HasPrefix(t, "[ ]") || strings.HasPrefix(t, "[x]") || strings.HasPrefix(t, "[X]") {
		if len(t) == 3 || t[3] == ' ' || t[3] == '\t' {
			lines[0].t = strings.TrimSpace(t[3:])
			attr += ` class="md-task"`
		}
	}
	w.b.WriteString("<li" + attr + ">")
	if lines[0].t != t {
		label, on := w.opt.Unchecked, ""
		if t[1] != ' ' {
			label, on = w.opt.Checked, " checked"
		}
		w.b.WriteString(`<input type="checkbox" disabled` + on + ` aria-label="` + html.EscapeString(label) + `"> `)
	}
	w.blocks(lines, depth+1, true)
	w.b.WriteString("</li>")
}
