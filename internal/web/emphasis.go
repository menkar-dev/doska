package web

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	emStar = iota
	emUnder
	emStrong
	emDel
	emKinds
)

var (
	emMark = [emKinds]string{"*", "_", "**", "~~"}
	emTag  = [emKinds]string{"em", "em", "strong", "del"}
)

type emPiece struct {
	at, kind int
	tag      string // empty: the mark stays text
	inWord   bool
}

// One pass: an opening mark waits for its pair, and a pair drops the marks opened inside it, so tags never cross.
// s is escaped; links and code are tokens already.
func emphasis(s string) string {
	if !strings.ContainsAny(s, "*_~") {
		return s
	}
	var pieces []emPiece
	open := [emKinds]int{-1, -1, -1, -1}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '*' && c != '_' && c != '~' {
			continue
		}
		end := i + 1
		for end < len(s) && s[end] == c {
			end++
		}
		var kinds []int
		switch n := end - i; {
		case c == '_' && n == 1:
			kinds = []int{emUnder}
		case c == '~' && n == 2:
			kinds = []int{emDel}
		case c == '*' && n == 1:
			kinds = []int{emStar}
		case c == '*' && n == 2:
			kinds = []int{emStrong}
		case c == '*' && n == 3 && open[emStar] > open[emStrong]: // the inner one closes first
			kinds = []int{emStar, emStrong}
		case c == '*' && n == 3:
			kinds = []int{emStrong, emStar}
		}
		at := i
		for _, k := range kinds {
			opens, closes, inWord, stray := emSides(s, i, end, k)
			p := emPiece{at: at, kind: k, inWord: inWord}
			at += len(emMark[k])
			if j := open[k]; closes && j >= 0 && !(inWord && pieces[j].inWord) {
				pieces[j].tag, p.tag = "<"+emTag[k]+">", "</"+emTag[k]+">"
				for o := range open {
					if open[o] >= j {
						open[o] = -1
					}
				}
			} else if opens {
				open[k] = len(pieces)
			} else if stray {
				open[k] = -1
			}
			pieces = append(pieces, p)
		}
		i = end - 1
	}
	var b strings.Builder
	last := 0
	for _, p := range pieces {
		if p.tag != "" {
			b.WriteString(s[last:p.at])
			b.WriteString(p.tag)
			last = p.at + len(emMark[p.kind])
		}
	}
	b.WriteString(s[last:])
	return b.String()
}

// What the run s[i:end] may do by its neighbours; the end of the text counts as a space. A single mark is strict:
// globs, paths, names and products are full of them. A stray one, as in "_a_.go", leaves the open one without a pair.
func emSides(s string, i, end, kind int) (opens, closes, inWord, stray bool) {
	prev, next, after := ' ', ' ', ' '
	if i > 0 {
		prev, _ = utf8.DecodeLastRuneInString(s[:i])
	}
	if end < len(s) {
		r, n := utf8.DecodeRuneInString(s[end:])
		next = r
		if end+n < len(s) {
			after, _ = utf8.DecodeRuneInString(s[end+n:])
		}
	}
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	spaceBefore, spaceAfter := unicode.IsSpace(prev), unicode.IsSpace(next)
	inWord = letter(prev) && letter(next)
	switch {
	case kind == emDel:
		return !spaceAfter, !spaceBefore, inWord, false
	case kind == emStrong && prev == '/' && next == '/':
		return false, false, inWord, false
	case kind == emStrong:
		// "** loose **" is bold, "**kwargs and **opts" is not
		opens = !spaceAfter || spaceBefore
		closes = !strings.ContainsRune("([{", prev) && (!spaceBefore || !letter(next) && !strings.ContainsRune("/.*_", next))
		return opens, closes, inWord, false
	}
	opens = !spaceAfter && !isWordRune(prev) && !strings.ContainsRune(`/\.-=$@#%+^)]}`, prev) && !strings.ContainsRune(`.,;:!?)]}/\|=»”`, next)
	closes = !spaceBefore && !isWordRune(next) && !strings.ContainsRune(`/\-=$@#%+^([{`, next) && !strings.ContainsRune(`/\([{|=«“„`, prev) &&
		!(next == '.' && (letter(after) || after == '*' || after == '/'))
	stray = !opens && !closes && !inWord && !(spaceBefore && spaceAfter)
	return opens, closes, inWord, stray
}
