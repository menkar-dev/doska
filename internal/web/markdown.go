package web

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/store"
)

// The whole input is escaped before markup, so HTML in a description never passes.

var (
	reCode = regexp.MustCompile("`([^`]+)`")
	reBold = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	// No token separator in the URL, so a ready fragment never expands inside href.
	reLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)\x{E000}]+)\)`)
	// Saved descriptions still use the path without v1. Foreign image URLs are not loaded.
	reImg    = regexp.MustCompile(`!\[([^\]]*)\]\((/api/(?:v1/)?attachments/[0-9]+/raw)\)`)
	reURL    = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)\x{E000}]+)`)
	reTaskID = regexp.MustCompile(`(^|[\s(,;])#(\d+)\b`)
	// The boundaries are checked in code, RE2 has no lookaround.
	rePlainKey = regexp.MustCompile(`[A-Z][A-Z0-9]{1,9}-[0-9]+`)
	reTableSep = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
	reOL       = regexp.MustCompile(`^\d+[.)]\s+`)
	reTok      = regexp.MustCompile("\uE000[0-9]+\uE000")
)

// Nil fields and nil itself are fine: #id shows the number and bare keys are not linked.
type mdRefs struct {
	key    func(id int64) (key, title string, exists bool)
	prefix func(p string) bool
}

// Code, links and URLs become tokens at once, else #12 inside href would turn into a nested <a>.
func inline(s string) string { return inlineRefs(s, nil) }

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
		return sm[1] + hold(`<a href="`+sm[2]+`" rel="noopener noreferrer" target="_blank">`+sm[2]+`</a>`)
	})
	s = reBold.ReplaceAllString(s, `<strong>$1</strong>`)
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
	next = strings.TrimSpace(next)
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
func writeTable(b *strings.Builder, lines []string, i int, refs *mdRefs) int {
	head, sep := tableCells(lines[i]), tableCells(lines[i+1])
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
				text = inlineRefs(cells[n], refs)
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
		t := strings.TrimSpace(lines[i])
		if !strings.Contains(t, "|") || strings.HasPrefix(t, "```") {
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
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var para []string
	list := ""
	flush := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + strings.Join(para, "<br>") + "</p>")
			para = nil
		}
	}
	closeList := func() {
		if list != "" {
			b.WriteString("</" + list + ">")
			list = ""
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "```"):
			flush()
			closeList()
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				code = append(code, lines[i])
			}
			b.WriteString("<pre><code>" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>")
		case t == "":
			flush()
			closeList()
		case i+1 < len(lines) && isTableHead(t, lines[i+1]):
			flush()
			closeList()
			i = writeTable(&b, lines, i, refs)
		case strings.HasPrefix(t, "#") && strings.TrimLeft(t, "#") != t && strings.HasPrefix(strings.TrimLeft(t, "#"), " "):
			flush()
			closeList()
			level := len(t) - len(strings.TrimLeft(t, "#"))
			if level > 3 {
				level = 3
			}
			h := string(rune('3' + level - 1)) // # becomes h3, the text sits inside the issue page
			b.WriteString("<h" + h + ">" + inlineRefs(strings.TrimSpace(strings.TrimLeft(t, "#")), refs) + "</h" + h + ">")
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || reOL.MatchString(t):
			flush()
			kind, item := "ul", ""
			if reOL.MatchString(t) {
				kind, item = "ol", reOL.ReplaceAllString(t, "")
			} else {
				item = t[2:]
			}
			if list != kind {
				closeList()
				b.WriteString("<" + kind + ">")
				list = kind
			}
			b.WriteString("<li>" + inlineRefs(item, refs) + "</li>")
		case strings.HasPrefix(t, "> "):
			flush()
			closeList()
			b.WriteString("<blockquote>" + inlineRefs(t[2:], refs) + "</blockquote>")
		default:
			closeList()
			para = append(para, inlineRefs(t, refs))
		}
	}
	flush()
	closeList()
	return template.HTML(b.String())
}
