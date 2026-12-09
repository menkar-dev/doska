package main

import (
	"html"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	reDropBlocks = regexp.MustCompile(`(?s)<(script|style)\b.*?</(script|style)>|<!--.*?-->`)
	reAttrText   = regexp.MustCompile(`\s(?:title|aria-label|placeholder|alt)="([^"]*)"`)
	reTag        = regexp.MustCompile(`(?s)<[^>]*>`)
	reLatinWord  = regexp.MustCompile(`[A-Za-z][A-Za-z']{2,}`)
)

// visibleText — текст страницы, как его видит пользователь: узлы и подписи атрибутов.
func visibleText(body string) string {
	body = reDropBlocks.ReplaceAllString(body, " ")
	var attrs []string
	for _, m := range reAttrText.FindAllStringSubmatch(body, -1) {
		attrs = append(attrs, m[1])
	}
	return html.UnescapeString(reTag.ReplaceAllString(body, " ") + " " + strings.Join(attrs, " "))
}

func TestZZRuLatin(t *testing.T) {
	known := map[string]bool{}
	for _, v := range catalogs[langRU] {
		for _, w := range reLatinWord.FindAllString(v, -1) {
			known[w] = true
		}
	}
	srv, tok := i18nServer(t)
	for _, p := range i18nTranslated {
		if p == "/login" {
			continue
		}
		_, body := i18nGet(t, srv, tok, p, "ru")
		seen := map[string]bool{}
		for _, w := range reLatinWord.FindAllString(visibleText(body), -1) {
			if !known[w] {
				seen[w] = true
			}
		}
		var ws []string
		for w := range seen {
			ws = append(ws, w)
		}
		sort.Strings(ws)
		t.Logf("%s: %v", p, ws)
	}
}
