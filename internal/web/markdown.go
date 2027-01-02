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
	"github.com/menkar-dev/doska/internal/markdown"
	"github.com/menkar-dev/doska/internal/store"
)

// The whole input is escaped before markup, so HTML in a description never passes.

var (
	// No token separator in the URL, so a ready fragment never expands inside href.
	reLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)\x{E000}]+)\)`)
	// Saved descriptions still use the path without v1. Foreign image URLs are not loaded.
	reImg    = regexp.MustCompile(`!\[([^\]]*)\]\((/api/(?:v1/)?attachments/[0-9]+/raw)\)`)
	reURL    = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)\x{E000}]+)`)
	reTaskID = regexp.MustCompile(`(^|[\s(,;>])#(\d+)\b`) // ">" ends a tag, that of the text is "&gt;"
	// The boundaries are checked in code, RE2 has no lookaround.
	rePlainKey = regexp.MustCompile(`[A-Z][A-Z0-9]{1,9}-[0-9]+`)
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
	s = markdown.CodeSpan.ReplaceAllStringFunc(s, func(m string) string {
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

func renderMarkdown(src string) template.HTML { return renderMarkdownRefs(src, nil) }

func renderMarkdownRefs(src string, refs *mdRefs) template.HTML {
	opt := markdown.Options{Inline: func(s string) string { return inlineRefs(s, refs) }}
	if refs != nil {
		opt.Checked, opt.Unchecked = refs.checked, refs.unchecked
	}
	return template.HTML(markdown.HTML(src, opt))
}
