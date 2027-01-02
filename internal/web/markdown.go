package web

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/emphasis"
	"github.com/menkar-dev/doska/internal/store"
)

// The whole input is escaped before markup, so HTML in a description never passes.

var (
	reCode = regexp.MustCompile("`([^`]+)`")
	// No token separator in the URL, so a ready fragment never expands inside href.
	reLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)\x{E000}]+)\)`)
	// Saved descriptions still use the path without v1. Foreign image URLs are not loaded.
	reImg    = regexp.MustCompile(`!\[([^\]]*)\]\((/api/(?:v1/)?attachments/[0-9]+/raw)\)`)
	reURL    = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)\x{E000}]+)`)
	reTaskID = regexp.MustCompile(`(^|[\s(,;>])#(\d+)\b`) // ">" ends a tag, that of the text is "&gt;"
	// The boundaries are checked in code, RE2 has no lookaround.
	rePlainKey = regexp.MustCompile(`[A-Z][A-Z0-9]{1,9}-[0-9]+`)
	reTableSep = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
	reTok      = regexp.MustCompile("\uE000[0-9]+\uE000")
)

// Nil fields and nil itself are fine: #id shows the number and bare keys are not linked.
type mdRefs struct {
	key    func(id int64) (key, title string, exists bool)
	prefix func(p string) bool
	// names of the checkboxes for screen readers
	checked, unchecked string
}

// Code, links and URLs become tokens at once, else #12 inside href would turn into a nested <a>.
func inlineRefs(s string, refs *mdRefs) string {
	s = strings.ReplaceAll(s, "\uE000", "") // \uE000 (private use area) separates tokens and must not come from the input.
	s = html.EscapeString(s)
	var toks []string
	hold := func(h string) string {
		toks = append(toks, h)
		return "\uE000" + strconv.Itoa(len(toks)-1) + "\uE000"
	}
	s = reCode.ReplaceAllStringFunc(s, func(m string) string {
		return hold("<code>" + m[1:len(m)-1] + "</code>")
	})
	s = reImg.ReplaceAllStringFunc(s, func(m string) string {
		sm := reImg.FindStringSubmatch(m)
		return hold(`<a href="` + sm[2] + `" target="_blank" rel="noopener"><img src="` + sm[2] + `" alt="` + sm[1] + `" loading="lazy"></a>`)
	})
	s = reLink.ReplaceAllStringFunc(s, func(m string) string {
		sm := reLink.FindStringSubmatch(m)
		return hold(`<a href="` + sm[2] + `" rel="noopener noreferrer" target="_blank">` + sm[1] + `</a>`)
	})
	s = reURL.ReplaceAllStringFunc(s, func(m string) string {
		sm := reURL.FindStringSubmatch(m)
		url, marks := sm[2], ""
		// "**see https://example.com**", but "https://example.com/*"
		if u := strings.TrimRight(url, "*.,;:!?"); strings.HasPrefix(url[len(u):], "*") && !strings.HasSuffix(u, "/") {
			url, marks = u, url[len(u):]
		}
		return sm[1] + hold(`<a href="`+url+`" rel="noopener noreferrer" target="_blank">`+url+`</a>`) + marks
	})
	s = emphasis.HTML(s)
	// before #id, so a key in the text of a ready link is not linked twice
	if refs != nil && refs.prefix != nil {
		s = linkPlainKeys(s, refs, hold)
	}
	s = reTaskID.ReplaceAllStringFunc(s, func(m string) string {
		sm := reTaskID.FindStringSubmatch(m)
		id, _ := strconv.ParseInt(sm[2], 10, 64)
		key, title := "", ""
		if refs != nil && refs.key != nil {
			k, t, ok := refs.key(id)
			if !ok {
				return m
			}
			// A token separator in a stored title would smuggle a foreign token into title="…" and open the attributes.
			key, title = k, strings.ReplaceAll(t, "", "")
		}
		text := "#" + sm[2]
		if key != "" {
			text = key
		}
		attr := ""
		if title != "" {
			// the title comes from the database, escape it here
			text += " " + html.EscapeString(store.ShortTitle(title))
			attr = ` title="` + html.EscapeString(strings.TrimSpace(title)) + `"`
		}
		return sm[1] + hold(`<a href="`+store.TaskHref(id, key)+`"`+attr+`>`+text+`</a>`)
	})
	// tokens nest (code in a link label), never deeper than their count
	for i := 0; i <= len(toks) && strings.Contains(s, "\uE000"); i++ {
		s = reTok.ReplaceAllStringFunc(s, func(m string) string {
			n, _ := strconv.Atoi(strings.Trim(m, ""))
			return toks[n]
		})
	}
	return s
}

// No letter, digit, "_", "-", "/", "." or "#" on either side, so paths and versions stay untouched.
func linkPlainKeys(s string, refs *mdRefs, hold func(string) string) string {
	var b strings.Builder
	last := 0
	for _, loc := range rePlainKey.FindAllStringIndex(s, -1) {
		st, en := loc[0], loc[1]
		if st > 0 {
			r, _ := utf8.DecodeLastRuneInString(s[:st])
			if strings.ContainsRune("_-/.#&", r) || isWordRune(r) {
				continue
			}
		}
		if en < len(s) {
			r, _ := utf8.DecodeRuneInString(s[en:])
			if strings.ContainsRune("_-/", r) || isWordRune(r) {
				continue
			}
		}
		key := s[st:en]
		if !refs.prefix(key[:strings.IndexByte(key, '-')]) {
			continue
		}
		b.WriteString(s[last:st])
		b.WriteString(hold(`<a href="/browse/` + key + `">` + key + `</a>`))
		last = en
	}
	b.WriteString(s[last:])
	return b.String()
}

// A letter or digit of any alphabet. The token separator counts too: a ready link or code stands there.
func isWordRune(r rune) bool {
	return r == '' || unicode.IsLetter(r) || unicode.IsDigit(r)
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
func (w *mdWriter) table(lines []mdLine, i int) int {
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
				text = inlineRefs(cells[n], w.refs)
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

func renderMarkdown(src string) template.HTML { return renderMarkdownRefs(src, nil) }

func renderMarkdownRefs(src string, refs *mdRefs) template.HTML {
	w := mdWriter{refs: refs}
	var lines []mdLine
	for _, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		lines = append(lines, newMDLine(raw))
	}
	w.blocks(lines, 0, false)
	return template.HTML(w.b.String())
}

// Each level reads its lines once more, so the limit keeps the time linear. Deeper items join the last list,
// a deeper ">" stays text.
const maxDepth = 12

// Cells added to short rows of all tables of a text. After that one wide cell ends a row, or a small text would
// make a huge page.
const maxPadded = 1000

type mdWriter struct {
	b      strings.Builder
	refs   *mdRefs
	padded int
}

type mdLine struct {
	raw, t string // t is trimmed
	indent int    // in columns, a tab goes to the next multiple of four
}

func newMDLine(raw string) mdLine {
	l := mdLine{raw: raw, t: strings.TrimSpace(raw)}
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
func (l mdLine) cut(n int) string {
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
func fenceEnd(lines []mdLine, i int) int {
	for i++; i < len(lines); i++ {
		if isFence(lines[i].t) {
			return i + 1
		}
	}
	return i
}

// The first line of an item is always text, and its first paragraph goes without <p>.
func (w *mdWriter) blocks(lines []mdLine, depth int, item bool) {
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
			para = append(para, inlineRefs(t, w.refs))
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
			w.b.WriteString("<h" + h + ">" + inlineRefs(strings.TrimSpace(strings.TrimLeft(t, "#")), w.refs) + "</h" + h + ">")
		case listItem(t).kind != "":
			flush()
			i = w.list(lines, i, depth)
		case depth < maxDepth && startsQuote(lines, i):
			flush()
			i = w.quote(lines, i, depth)
		default:
			para = append(para, inlineRefs(t, w.refs))
		}
	}
	flush()
}

func startsTable(lines []mdLine, i int) bool {
	return i+1 < len(lines) && isTableHead(lines[i].t, lines[i+1].t)
}

// ">5" and ">= 5" are comparisons, no quote.
func isQuote(t string) bool {
	return t == ">" || len(t) > 1 && t[0] == '>' && t[1] != '=' && (t[1] < '0' || t[1] > '9')
}

// ">>> " begins a line of a Python session. An empty ">" begins a quote only when the quote goes on.
func startsQuote(lines []mdLine, i int) bool {
	t := lines[i].t
	if t == ">" {
		return i+1 < len(lines) && isQuote(lines[i+1].t)
	}
	return isQuote(t) && !strings.HasPrefix(t, ">>> ")
}

// Returns the number of the quote's last line.
func (w *mdWriter) quote(lines []mdLine, i, depth int) int {
	var inner []mdLine
	for ; i < len(lines) && isQuote(lines[i].t); i++ {
		inner = append(inner, newMDLine(strings.TrimPrefix(lines[i].t[1:], " ")))
	}
	w.b.WriteString("<blockquote>")
	w.blocks(inner, depth+1, false)
	w.b.WriteString("</blockquote>")
	return i - 1
}

type mdItem struct {
	kind string // ul, ol or "" when the line is no item
	num  int
	text string
}

// More than three digits are a year or an amount, not the number of an item.
func listItem(t string) mdItem {
	n := 0
	for n < len(t) && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	it := mdItem{kind: "ol"}
	switch {
	case n == 0 && t != "" && (t[0] == '-' || t[0] == '*'):
		it.kind = "ul"
	case n >= 1 && n <= 3 && n < len(t) && (t[n] == '.' || t[n] == ')'):
		it.num, _ = strconv.Atoi(t[:n])
	default:
		return mdItem{}
	}
	if n+1 >= len(t) || t[n+1] != ' ' && t[n+1] != '\t' {
		return mdItem{}
	}
	it.text = strings.TrimSpace(t[n+1:])
	return it
}

// Returns the number of the list's last line. Empty lines do not end a list, an item of the other kind does.
func (w *mdWriter) list(lines []mdLine, i, depth int) int {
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
		w.item(append([]mdLine{{t: it.text}}, lines[next+1:end]...), attr, depth)
		for next = end; next < len(lines) && lines[next].t == ""; next++ {
		}
	}
	w.b.WriteString("</" + first.kind + ">")
	return end - 1
}

// What is indented by two columns or more belongs to the item.
func itemEnd(lines []mdLine, i, depth int) int {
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
func (w *mdWriter) item(lines []mdLine, attr string, depth int) {
	t := lines[0].t
	if strings.HasPrefix(t, "[ ]") || strings.HasPrefix(t, "[x]") || strings.HasPrefix(t, "[X]") {
		if len(t) == 3 || t[3] == ' ' || t[3] == '\t' {
			lines[0].t = strings.TrimSpace(t[3:])
			attr += ` class="md-task"`
		}
	}
	w.b.WriteString("<li" + attr + ">")
	if lines[0].t != t {
		var label, on string
		switch {
		case t[1] != ' ' && w.refs != nil:
			label, on = w.refs.checked, " checked"
		case t[1] != ' ':
			on = " checked"
		case w.refs != nil:
			label = w.refs.unchecked
		}
		w.b.WriteString(`<input type="checkbox" disabled` + on + ` aria-label="` + html.EscapeString(label) + `"> `)
	}
	w.blocks(lines, depth+1, true)
	w.b.WriteString("</li>")
}
