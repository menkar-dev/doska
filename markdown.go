package main

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
)

// Маленький markdown: заголовки, списки, блоки кода, цитаты, `код`, **жирный**,
// [ссылки](http…), голые URL, картинки вложений ![…](/api/attachments/N/raw) и
// #123 как ссылка на задачу. Всё прочее — текст.
// Своя реализация, а не библиотека: зависимость ради описаний задач не окупается.
// Вход экранируется целиком до разметки, поэтому HTML из описания не проходит.

var (
	reCode   = regexp.MustCompile("`([^`]+)`")
	reBold   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reLink   = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)`)
	// ![подпись](/api/attachments/N/raw) — картинка из вложений задачи (вставка в
	// описание, DOSKA-55). Только этот путь: чужие адреса картинками не грузим.
	reImg = regexp.MustCompile(`!\[([^\]]*)\]\((/api/attachments/[0-9]+/raw)\)`)
	reURL    = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)]+)`)
	reTaskID = regexp.MustCompile(`(^|[\s(,;])#(\d+)\b`)
	reOL     = regexp.MustCompile(`^\d+[.)]\s+`)
	reTok    = regexp.MustCompile("\uE000[0-9]+\uE000")
)

// inline размечает строку. Код, ссылки и голые URL вырезаются в токены
// сразу, как только найдены, — дальше правила работают только по оставшемуся
// тексту. Иначе #12 внутри href превращался бы во вложенную <a> посреди
// атрибута, а URL в подписи ссылки — во вторую ссылку.
func inline(s string) string {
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
	s = reTaskID.ReplaceAllString(s, `$1<a href="/t/$2">#$2</a>`)
	// Токены могут лежать один в другом (код в подписи ссылки): раскрываем,
	// пока есть что раскрывать; глубже числа токенов вложенность не бывает.
	for i := 0; i <= len(toks) && strings.Contains(s, "\uE000"); i++ {
		s = reTok.ReplaceAllStringFunc(s, func(m string) string {
			n, _ := strconv.Atoi(strings.Trim(m, ""))
			return toks[n]
		})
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
