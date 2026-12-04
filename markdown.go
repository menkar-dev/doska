package main

import (
	"html"
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
	// Ключ в тексте: границы (что до и после) проверяет код — в RE2 нет lookaround.
	rePlainKey = regexp.MustCompile(`[A-Z][A-Z0-9]{1,9}-[0-9]+`)
	reOL     = regexp.MustCompile(`^\d+[.)]\s+`)
	reTok    = regexp.MustCompile("\uE000[0-9]+\uE000")
)

// mdRefs — справочник для ссылок на задачи в тексте. nil-поля и сам nil
// допустимы: тогда #id ссылается по номеру, а голые ключи не размечаются.
type mdRefs struct {
	key    func(id int64) (key, title string, exists bool) // ключ и название задачи по номеру
	prefix func(p string) bool                      // есть ли такой префикс проекта
}

// taskHref — адрес страницы задачи: по ключу, а без ключа (задача вне проекта) по номеру.
func taskHref(id int64, key string) string {
	if key != "" {
		return "/browse/" + key
	}
	return "/browse/" + strconv.FormatInt(id, 10)
}

// inline размечает строку. Код, ссылки и голые URL вырезаются в токены
// сразу, как только найдены, — дальше правила работают только по оставшемуся
// тексту. Иначе #12 внутри href превращался бы во вложенную <a> посреди
// атрибута, а URL в подписи ссылки — во вторую ссылку.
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
	// Голые ключи KEY-123: только существующие префиксы, и до #id, чтобы
	// ключ в тексте уже готовой ссылки не размечался второй раз.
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
				return m // такой задачи нет — остаётся текстом
			}
			// Название — из базы: разделитель токенов в нём подсунул бы чужой токен
			// внутрь title="…" и открыл бы атрибуты ссылки (ревью r5, S3).
			key, title = k, strings.ReplaceAll(t, "", "")
		}
		text := "#" + sm[2]
		if key != "" {
			text = key
		}
		attr := ""
		if title != "" {
			// Название уже экранировано вместе со всей строкой? Нет — оно из базы, экранируем здесь.
			text += " " + html.EscapeString(shortTitle(title))
			attr = ` title="` + html.EscapeString(strings.TrimSpace(title)) + `"`
		}
		return sm[1] + hold(`<a href="`+taskHref(id, key)+`"`+attr+`>`+text+`</a>`)
	})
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

// linkPlainKeys заменяет KEY-123 на ссылку-токен. Слева и справа от ключа не
// должно быть буквы, цифры, «_», «-», «/», «.» и «#»: так не трогаются куски
// слов, путей и версий.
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

// isWordRune — часть слова: буква или цифра любого алфавита. Кавычки-ёлочки,
// тире, многоточие и неразрывный пробел словом не считаются — ключ рядом с ними
// ссылается (ревью r5, S4). Разделитель токенов  — граница, к которой
// ключ не клеится: рядом лежит уже готовая ссылка или код.
func isWordRune(r rune) bool {
	return r == '' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func renderMarkdown(src string) template.HTML { return renderMarkdownRefs(src, nil) }

func renderMarkdownRefs(src string, refs *mdRefs) template.HTML {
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
