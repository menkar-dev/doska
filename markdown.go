package main

import (
	"html"
	"html/template"
	"regexp"
	"strings"
)

// Маленький markdown: заголовки, списки, блоки кода, цитаты, `код`, **жирный**,
// [ссылки](http…), голые URL и #123 как ссылка на задачу. Всё прочее — текст.
// Своя реализация, а не библиотека: зависимость ради описаний задач не окупается.
// Вход экранируется целиком до разметки, поэтому HTML из описания не проходит.

var (
	reCode   = regexp.MustCompile("`([^`]+)`")
	reBold   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reLink   = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)`)
	reURL    = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)]+)`)
	reTaskID = regexp.MustCompile(`(^|[\s(,;])#(\d+)\b`)
	reOL     = regexp.MustCompile(`^\d+[.)]\s+`)
)

func inline(s string) string {
	s = html.EscapeString(s)
	// Код вырезаем, чтобы внутри него не срабатывали остальные правила.
	var codes []string
	s = reCode.ReplaceAllStringFunc(s, func(m string) string {
		codes = append(codes, "<code>"+m[1:len(m)-1]+"</code>")
		return "\x00" + string(rune('A'+len(codes)-1)) + "\x00"
	})
	s = reLink.ReplaceAllString(s, `<a href="$2" rel="noopener" target="_blank">$1</a>`)
	s = reURL.ReplaceAllString(s, `$1<a href="$2" rel="noopener" target="_blank">$2</a>`)
	s = reBold.ReplaceAllString(s, `<strong>$1</strong>`)
	s = reTaskID.ReplaceAllString(s, `$1<a href="/t/$2">#$2</a>`)
	for i, c := range codes {
		s = strings.Replace(s, "\x00"+string(rune('A'+i))+"\x00", c, 1)
	}
	return s
}

func renderMarkdown(src string) template.HTML {
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var para []string
	list := "" // "ul" | "ol" | ""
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
		case strings.HasPrefix(t, "#") && strings.TrimLeft(t, "#") != t && strings.HasPrefix(strings.TrimLeft(t, "#"), " "):
			flush()
			closeList()
			level := len(t) - len(strings.TrimLeft(t, "#"))
			if level > 3 {
				level = 3
			}
			h := string(rune('3' + level - 1)) // # → h3, ## → h4, ### → h5: внутри страницы задачи
			b.WriteString("<h" + h + ">" + inline(strings.TrimSpace(strings.TrimLeft(t, "#"))) + "</h" + h + ">")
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
			b.WriteString("<li>" + inline(item) + "</li>")
		case strings.HasPrefix(t, "> "):
			flush()
			closeList()
			b.WriteString("<blockquote>" + inline(t[2:]) + "</blockquote>")
		default:
			closeList()
			para = append(para, inline(t))
		}
	}
	flush()
	closeList()
	return template.HTML(b.String())
}
