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

// Вход экранируется целиком до разметки, поэтому HTML из описания не проходит.

var (
	reCode = regexp.MustCompile("`([^`]+)`")
	reBold = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	// в адресе нет разделителя токенов: готовый фрагмент не раскрывается внутри href
	reLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)\x{E000}]+)\)`)
	// старый путь без v1 остался в сохранённых описаниях; чужие адреса картинками не грузим
	reImg    = regexp.MustCompile(`!\[([^\]]*)\]\((/api/(?:v1/)?attachments/[0-9]+/raw)\)`)
	reURL    = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)\x{E000}]+)`)
	reTaskID = regexp.MustCompile(`(^|[\s(,;])#(\d+)\b`)
	// границы проверяет код: в RE2 нет lookaround
	rePlainKey = regexp.MustCompile(`[A-Z][A-Z0-9]{1,9}-[0-9]+`)
	reTableSep = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
	reOL       = regexp.MustCompile(`^\d+[.)]\s+`)
	reTok      = regexp.MustCompile("\uE000[0-9]+\uE000")
)

// nil-поля и сам nil допустимы: тогда #id по номеру, голые ключи не размечаются
type mdRefs struct {
	key    func(id int64) (key, title string, exists bool)
	prefix func(p string) bool
}

// код, ссылки и URL вырезаются в токены сразу: иначе #12 внутри href стал бы вложенной <a>
func inline(s string) string { return inlineRefs(s, nil) }

func inlineRefs(s string, refs *mdRefs) string {
	s = strings.ReplaceAll(s, "\uE000", "") // \uE000 — разделитель токенов (символ частной зоны Unicode), во входе ему не место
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
	// до #id, чтобы ключ в тексте готовой ссылки не размечался второй раз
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
				return m // остаётся текстом
			}
			// Название из базы: разделитель токенов в нём подсунул бы чужой токен в title="…" и
			// открыл бы атрибуты ссылки.
			key, title = k, strings.ReplaceAll(t, "", "")
		}
		text := "#" + sm[2]
		if key != "" {
			text = key
		}
		attr := ""
		if title != "" {
			// название из базы, экранируем здесь
			text += " " + html.EscapeString(store.ShortTitle(title))
			attr = ` title="` + html.EscapeString(strings.TrimSpace(title)) + `"`
		}
		return sm[1] + hold(`<a href="`+store.TaskHref(id, key)+`"`+attr+`>`+text+`</a>`)
	})
	// токены вкладываются (код в подписи ссылки); глубже их числа не бывает
	for i := 0; i <= len(toks) && strings.Contains(s, "\uE000"); i++ {
		s = reTok.ReplaceAllStringFunc(s, func(m string) string {
			n, _ := strconv.Atoi(strings.Trim(m, ""))
			return toks[n]
		})
	}
	return s
}

// слева и справа не буква, цифра, «_», «-», «/», «.» и «#»: не трогаются пути и версии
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

// isWordRune — часть слова: буква или цифра любого алфавита. Разделитель токенов 
// — граница, к которой ключ не клеится: рядом лежит уже готовая ссылка или код.
func isWordRune(r rune) bool {
	return r == '' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// Таблица начинается только с шапки и строки-разделителя с тем же числом ячеек.
func isTableHead(head, next string) bool {
	next = strings.TrimSpace(next)
	return strings.Contains(head, "|") && strings.Contains(next, "|") && reTableSep.MatchString(next) &&
		len(tableCells(head)) == len(tableCells(next))
}

// «|» внутри `кода` и после обратной косой черты ячейку не делит.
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

// writeTable возвращает номер последней строки таблицы.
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
		if len(cells) > len(head) { // лишнее не теряем: дописываем в последнюю ячейку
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
			h := string(rune('3' + level - 1)) // # → h3: внутри страницы задачи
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
