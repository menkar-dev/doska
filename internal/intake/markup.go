package intake

// Разметка Jira → markdown доски (только то, что она показывает). Текст чужой и может быть враждебным, поэтому всё
// здесь линейно по длине: без регулярок и без повторных поисков от одной точки.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Форматы текста описаний и комментариев.
const (
	TextJira  = "jira"
	TextPlain = "plain"
)

// joiner — невидимый знак, разрывающий «#12» и «@имя»: доска не сделает из них ссылку и упоминание.
const joiner = "\u2060"

const (
	cellWidth = 30
	cellCols  = 30
	// padBudget — после этого объёма ячейки таблицы не выравниваются: всё равно обрежется по пределу поля.
	padBudget  = 128 << 10
	paramLimit = 200
)

// FromJira переводит разметку. Чего доска не показывает и что непонятно, остаётся текстом; содержимое
// {code} и {noformat} не меняется.
func FromJira(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	c := &converter{}
	var plain strings.Builder
	quote, noQuote, noClose := false, false, map[string]bool{}
	flush := func() {
		if plain.Len() > 0 {
			c.text(plain.String(), quote)
			plain.Reset()
		}
	}
	last := 0
	for i := 0; i < len(s); {
		j := strings.IndexByte(s[i:], '{')
		if j < 0 {
			break
		}
		i += j
		rest := s[i:]
		switch {
		case strings.HasPrefix(rest, "{quote}"):
			end := i + len("{quote}")
			if !quote {
				if noQuote || !strings.Contains(s[end:], "{quote}") {
					noQuote = true
					i = end
					continue
				}
			}
			plain.WriteString(s[last:i])
			flush()
			quote = !quote
			i, last = end, end
		case strings.HasPrefix(rest, "{code}"), strings.HasPrefix(rest, "{code:"),
			strings.HasPrefix(rest, "{noformat}"), strings.HasPrefix(rest, "{noformat:"):
			name := "code"
			if rest[1] == 'n' {
				name = "noformat"
			}
			head := rest[:min(len(rest), paramLimit)]
			open := strings.IndexByte(head, '}')
			closer := "{" + name + "}"
			if open < 0 || strings.IndexByte(head[:open], '\n') >= 0 || noClose[name] {
				i++
				continue
			}
			from := i + open + 1
			n := strings.Index(s[from:], closer)
			if n < 0 {
				noClose[name] = true
				i++
				continue
			}
			plain.WriteString(s[last:i])
			flush()
			c.code(s[from : from+n])
			i = from + n + len(closer)
			last = i
		default:
			i++
		}
	}
	plain.WriteString(s[last:])
	flush()
	return strings.TrimRight(c.b.String(), "\n")
}

type converter struct{ b strings.Builder }

func (c *converter) line(s string) {
	c.b.WriteString(s)
	c.b.WriteByte('\n')
}

// code — блок как есть. Строка с ``` внутри закрыла бы блок доски раньше времени, поэтому разрывается.
func (c *converter) code(body string) {
	body = strings.TrimSuffix(strings.TrimPrefix(body, "\n"), "\n")
	c.line("```")
	for _, l := range strings.Split(body, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "```") {
			l = strings.Replace(l, "```", joiner+"```", 1)
		}
		c.line(l)
	}
	c.line("```")
}

func (c *converter) text(s string, quote bool) {
	// Перевод строки вокруг макроса принадлежит самому макросу.
	s = strings.TrimSuffix(strings.TrimPrefix(s, "\n"), "\n")
	lines := strings.Split(s, "\n")
	out := func(v string) {
		if quote && v != "" {
			v = "> " + v
		}
		c.line(v)
	}
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		switch {
		case t == "":
			c.line("")
		case t[0] == '|':
			j := i
			for j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "|") {
				j++
			}
			c.table(lines[i:j])
			i = j - 1
		case strings.HasPrefix(t, "```"):
			out(joiner + inlineJira(t, false))
		case len(t) > 4 && t[0] == 'h' && t[1] >= '1' && t[1] <= '6' && t[2] == '.' && t[3] == ' ':
			out(strings.Repeat("#", int(t[1]-'0')) + " " + inlineJira(strings.TrimSpace(t[4:]), false))
		case strings.HasPrefix(t, "bq. "):
			out("> " + inlineJira(strings.TrimSpace(t[4:]), false))
		default:
			if depth, ordered, rest, ok := listItem(t); ok {
				mark := "- "
				if ordered {
					mark = "1. "
				}
				out(strings.Repeat("  ", min(depth, 8)-1) + mark + inlineJira(rest, false))
				continue
			}
			out(inlineJira(t, false))
		}
	}
}

// listItem — «* », «** », «# », «#* », «- ».
func listItem(t string) (depth int, ordered bool, rest string, ok bool) {
	n := 0
	for n < len(t) && (t[n] == '*' || t[n] == '#' || t[n] == '-') {
		n++
	}
	if n == 0 || n >= len(t) || t[n] != ' ' || strings.Contains(t[:n], "-") && n > 1 {
		return 0, false, "", false
	}
	return n, t[n-1] == '#', strings.TrimSpace(t[n:]), true
}

// table — доска таблиц не показывает: блок кода с выровненными колонками.
func (c *converter) table(lines []string) {
	rows := make([][]string, len(lines))
	header := make([]bool, len(lines))
	var width []int
	for i, l := range lines {
		t := strings.TrimSpace(l)
		header[i] = strings.HasPrefix(t, "||")
		for _, cell := range splitRow(t) {
			rows[i] = append(rows[i], inlineJira(strings.TrimSpace(cell), true))
		}
		if len(rows[i]) > cellCols {
			continue
		}
		for k, cell := range rows[i] {
			if k == len(width) {
				width = append(width, 0)
			}
			width[k] = max(width[k], min(utf8.RuneCountInString(cell), cellWidth))
		}
	}
	c.line("```")
	for i, row := range rows {
		c.b.WriteByte('|')
		for k, cell := range row {
			c.b.WriteByte(' ')
			c.b.WriteString(cell)
			if len(row) <= cellCols && k < len(row)-1 && c.b.Len() < padBudget {
				c.b.WriteString(strings.Repeat(" ", max(0, width[k]-utf8.RuneCountInString(cell))))
			}
			c.b.WriteString(" |")
		}
		c.b.WriteByte('\n')
		if header[i] && len(row) <= cellCols && c.b.Len() < padBudget && (i+1 == len(rows) || !header[i+1]) {
			c.b.WriteByte('|')
			for k := range row {
				c.b.WriteString(strings.Repeat("-", width[k]+2))
				c.b.WriteByte('|')
			}
			c.b.WriteByte('\n')
		}
	}
	c.line("```")
}

// splitRow — ячейки строки таблицы; «|» внутри [ссылки] и {{кода}} — не разделитель.
func splitRow(t string) []string {
	var cells []string
	bracket, mono, start := 0, false, 0
	for i := 0; i < len(t); i++ {
		switch {
		case t[i] == '\\':
			i++
		case strings.HasPrefix(t[i:], "{{"):
			mono, i = true, i+1
		case strings.HasPrefix(t[i:], "}}"):
			mono, i = false, i+1
		case t[i] == '[':
			bracket = 1
		case t[i] == ']':
			bracket = 0
		case t[i] == '|' && bracket == 0 && !mono:
			cells = append(cells, t[start:i])
			if i+1 < len(t) && t[i+1] == '|' {
				i++
			}
			start = i + 1
		}
	}
	cells = append(cells, t[min(start, len(t)):])
	// До первого разделителя и после последнего — пусто.
	if len(cells) > 0 && strings.TrimSpace(cells[0]) == "" {
		cells = cells[1:]
	}
	if n := len(cells); n > 0 && strings.TrimSpace(cells[n-1]) == "" {
		cells = cells[:n-1]
	}
	return cells
}

type piece struct {
	s                 string
	mark              byte // '*' или '_' у знака-кандидата
	canOpen, canClose bool
	paired            bool
}

// inlineJira — разметка внутри строки; plain — без неё вовсе (ячейка таблицы).
func inlineJira(s string, plain bool) string {
	var pieces []piece
	last := 0
	emit := func(at int, p piece, n int) {
		if at > last {
			pieces = append(pieces, piece{s: s[last:at]})
		}
		pieces = append(pieces, p)
		last = at + n
	}
	nextOpen, nextClose := -1, -1
	noMono := false
	next := func(pos *int, from int, c byte) int {
		if *pos < from {
			if j := strings.IndexByte(s[from:], c); j >= 0 {
				*pos = from + j
			} else {
				*pos = len(s)
			}
		}
		return *pos
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("*_{}[]|-#!+^~?", s[i+1]) >= 0:
			emit(i, piece{s: s[i+1 : i+2]}, 2)
			i++
		case c == '{' && strings.HasPrefix(s[i:], "{{") && !noMono:
			j := strings.Index(s[i+2:], "}}")
			if j < 0 {
				noMono = true
				continue
			}
			inner := s[i+2 : i+2+j]
			if inner == "" || strings.Contains(inner, "`") {
				continue
			}
			if !plain {
				inner = "`" + inner + "`"
			}
			emit(i, piece{s: inner}, j+4)
			i += j + 3
		case c == '{' && (strings.HasPrefix(s[i:], "{color}") || strings.HasPrefix(s[i:], "{color:")):
			head := s[i:min(len(s), i+40)]
			j := strings.IndexByte(head, '}')
			if j < 0 {
				continue
			}
			emit(i, piece{}, j+1)
			i += j
		case c == '[':
			end := next(&nextClose, i+1, ']')
			if end >= len(s) || next(&nextOpen, i+1, '[') < end {
				continue
			}
			if v, ok := jiraLink(s[i+1:end], plain); ok {
				emit(i, piece{s: v}, end-i+1)
				i = end
			}
		case c == 'h' && (strings.HasPrefix(s[i:], "http://") || strings.HasPrefix(s[i:], "https://")):
			// Адрес копируется целиком: «_» и «*» в нём не разметка.
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != ']' && s[j] != '|' {
				j++
			}
			i = j - 1
		case c == '*' || c == '_':
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			after, _ := utf8.DecodeRuneInString(s[i+1:])
			p := piece{s: s[i : i+1], mark: c}
			p.canOpen = (i == 0 || !isWord(prev)) && i+1 < len(s) && !unicode.IsSpace(after) && after != rune(c)
			p.canClose = i > 0 && !unicode.IsSpace(prev) && prev != rune(c) && (i+1 == len(s) || !isWord(after))
			emit(i, p, 1)
		}
	}
	if last < len(s) {
		pieces = append(pieces, piece{s: s[last:]})
	}
	open := map[byte]int{}
	for i := range pieces {
		p := &pieces[i]
		if p.mark == 0 {
			continue
		}
		if j, ok := open[p.mark]; ok && p.canClose && i > j+1 {
			pieces[j].paired, p.paired = true, true
			delete(open, p.mark)
		} else if !ok && p.canOpen {
			open[p.mark] = i
		}
	}
	var b strings.Builder
	for _, p := range pieces {
		switch {
		case !p.paired:
			b.WriteString(p.s)
		case p.mark == '*' && !plain:
			b.WriteString("**")
		}
	}
	return b.String()
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func isWeb(u string) bool {
	return (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && !strings.ContainsAny(u, " \t<>\"")
}

// jiraLink — содержимое [...]: «текст|адрес», «адрес», «~человек». Прочее (вложения, якоря, не веб) остаётся текстом.
func jiraLink(body string, plain bool) (string, bool) {
	label, url, both := strings.Cut(body, "|")
	if !both {
		switch {
		case strings.HasPrefix(body, "~") && len(body) > 1:
			return "@" + body[1:], true
		case isWeb(body):
			return body, true
		}
		return "", false
	}
	url, _, _ = strings.Cut(url, "|") // третья часть — подсказка
	url = strings.TrimSpace(url)
	if !isWeb(url) {
		return "", false
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return url, true
	}
	label = inlineJira(label, true)
	if plain {
		return label + " (" + url + ")", true
	}
	// Скобка закрыла бы ссылку раньше времени.
	return "[" + label + "](" + strings.ReplaceAll(url, ")", "%29") + ")", true
}

// Neutralize разрывает в markdown вне кода «#12» и «@имя», чтобы они не стали ссылкой на чужую задачу и упоминанием.
func Neutralize(s string) string {
	if !strings.ContainsAny(s, "#@") {
		return s
	}
	var b strings.Builder
	fence := false
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fence = !fence
			b.WriteString(line)
			continue
		}
		if fence {
			b.WriteString(line)
			continue
		}
		neutralizeLine(&b, line)
	}
	return b.String()
}

func neutralizeLine(b *strings.Builder, line string) {
	last := 0
	noCode := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '`' && !noCode {
			j := strings.IndexByte(line[i+1:], '`')
			if j < 0 {
				noCode = true
			} else if j > 0 {
				i += j + 1
			}
			continue
		}
		if c != '#' && c != '@' || i+1 >= len(line) {
			continue
		}
		prev, _ := utf8.DecodeLastRuneInString(line[:i])
		after, _ := utf8.DecodeRuneInString(line[i+1:])
		start := i == 0 || !isWord(prev)
		switch {
		case c == '#' && unicode.IsDigit(after) && start && prev != '/' && prev != '=':
		case c == '@' && isWord(after) && (start && !strings.ContainsRune("_.@/-", prev)):
		default:
			continue
		}
		b.WriteString(line[last : i+1])
		b.WriteString(joiner)
		last = i + 1
	}
	b.WriteString(line[last:])
}
