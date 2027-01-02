// Package emphasis finds the pairs of *, _, ** and ~~ in a line. The page shows by it, and the import from Jira
// escapes by it, so both agree on what a pair is.
package emphasis

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	star = iota
	under
	strong
	del
	kinds
)

var (
	markOf = [kinds]string{"*", "_", "**", "~~"}
	tagOf  = [kinds]string{"em", "em", "strong", "del"}
)

// The page puts ready links and code between two of these.
const token = '\uE000'

// n equal marks in a row; an escaped run has a backslash before each.
type run struct {
	at, end, n int
	c          byte
	escaped    bool
}

type half struct {
	at, kind     int
	closes, both bool // both: letters on both sides
	escaped      bool
}

func isMark(c byte) bool { return c == '*' || c == '_' || c == '~' }

// HTML sets the tags of the pairs. An escaped pair is shown without backslashes; any other backslash is text, so
// paths and regular expressions keep theirs. s is escaped HTML.
func HTML(s string) string {
	if !strings.ContainsAny(s, "*_~") {
		return s
	}
	var bare, escaped []run
	for i := 0; i < len(s); {
		r := run{at: i, c: s[i]}
		step := 1
		if s[i] == '\\' && i+1 < len(s) {
			r.c, r.escaped, step = s[i+1], true, 2
		}
		if !isMark(r.c) {
			i++
			continue
		}
		for i+step <= len(s) && s[i+step-1] == r.c && (step == 1 || s[i] == '\\') {
			i += step
			r.n++
		}
		r.end = i
		if r.escaped {
			escaped = append(escaped, r)
		} else {
			bare = append(bare, r)
		}
	}
	put := make(map[int]half)
	for _, runs := range [][]run{bare, escaped} {
		for _, h := range pairs(s, runs) {
			put[h.at] = h
		}
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); i++ {
		h, ok := put[i]
		if !ok {
			continue
		}
		b.WriteString(s[last:i])
		mark := markOf[h.kind]
		last = i + len(mark)
		switch {
		case h.escaped:
			b.WriteString(mark)
			last += len(mark)
		case h.closes:
			b.WriteString("</" + tagOf[h.kind] + ">")
		default:
			b.WriteString("<" + tagOf[h.kind] + ">")
		}
		i = last - 1
	}
	b.WriteString(s[last:])
	return b.String()
}

// Mark is the place of a mark that must stay a character; Escaped tells that the author escaped it.
type Mark struct {
	At      int
	Escaped bool
}

// Escape puts backslashes before the marks that would make a pair in spite of an escape.
func Escape(s string, marks []Mark) string {
	var runs []run
	for _, m := range marks {
		if n := len(runs) - 1; n >= 0 && runs[n].end == m.At && runs[n].c == s[m.At] {
			runs[n].end++
			runs[n].n++
			runs[n].escaped = runs[n].escaped || m.Escaped
			continue
		}
		runs = append(runs, run{at: m.At, end: m.At + 1, n: 1, c: s[m.At], escaped: m.Escaped})
	}
	before := map[int]bool{}
	found := pairs(s, runs)
	for i := 0; i < len(found); i += 2 {
		if found[i].escaped || found[i+1].escaped {
			for _, h := range found[i : i+2] {
				for k := range markOf[h.kind] {
					before[h.at+k] = true
				}
			}
		}
	}
	if len(before) == 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if before[i] {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Returns the opening and the closing half of each pair, one after the other. One pass: an opening mark waits for its
// pair, and a pair drops the marks opened inside it, so pairs never cross.
func pairs(s string, runs []run) []half {
	var found []half
	var open [kinds]*half
	for _, r := range runs {
		var ks []int
		switch {
		case r.c == '_' && r.n == 1:
			ks = []int{under}
		case r.c == '~' && r.n == 2:
			ks = []int{del}
		case r.c == '*' && r.n == 1:
			ks = []int{star}
		case r.c == '*' && r.n == 2:
			ks = []int{strong}
		case r.c == '*' && r.n == 3 && open[star] != nil && (open[strong] == nil || open[star].at > open[strong].at): // the inner one closes first
			ks = []int{star, strong}
		case r.c == '*' && r.n == 3:
			ks = []int{strong, star}
		}
		at := r.at
		for _, k := range ks {
			opens, closes, both, stray := sides(s, r.at, r.end, k)
			h := half{at: at, kind: k, both: both, escaped: r.escaped}
			at += len(markOf[k]) * (r.end - r.at) / r.n
			if o := open[k]; closes && o != nil && !(both && o.both) {
				h.closes = true
				found = append(found, *o, h)
				for i := range open {
					if open[i] != nil && open[i].at >= o.at {
						open[i] = nil
					}
				}
			} else if opens {
				open[k] = &h
			} else if stray {
				open[k] = nil
			}
		}
	}
	return found
}

// What the run s[i:end] may do by its neighbours; the end of the text counts as a space. A single mark is strict:
// globs, paths, names and products are full of them. A stray one, as in "_a_.go", leaves the open one without a pair.
func sides(s string, i, end, kind int) (opens, closes, both, stray bool) {
	prev, next, after := ' ', ' ', ' '
	if i > 0 {
		prev, _ = utf8.DecodeLastRuneInString(s[:i])
	}
	if end+1 < len(s) && s[end] == '\\' && isMark(s[end+1]) {
		end++
	}
	if end < len(s) {
		r, n := utf8.DecodeRuneInString(s[end:])
		next = r
		if end+n < len(s) {
			after, _ = utf8.DecodeRuneInString(s[end+n:])
		}
	}
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	// the import sees a backtick where the page has a token
	word := func(r rune) bool { return letter(r) || r == token || r == '`' }
	spaceBefore, spaceAfter := unicode.IsSpace(prev), unicode.IsSpace(next)
	both = letter(prev) && letter(next)
	switch {
	case kind == del:
		return !spaceAfter, !spaceBefore, both, false
	case kind == strong && prev == '/' && next == '/':
		return false, false, both, false
	case kind == strong:
		// "** loose **" is bold, "**kwargs and **opts" is not
		opens = !spaceAfter || spaceBefore
		closes = !strings.ContainsRune("([{", prev) && (!spaceBefore || !letter(next) && !strings.ContainsRune("/.*_", next))
		return opens, closes, both, false
	}
	opens = !spaceAfter && !word(prev) && !strings.ContainsRune(`/\.-=$@#%+^)]}`, prev) && !strings.ContainsRune(`.,;:!?)]}/\|=»”`, next)
	closes = !spaceBefore && !word(next) && !strings.ContainsRune(`/\-=$@#%+^([{`, next) && !strings.ContainsRune(`/\([{|=«“„`, prev) &&
		!(next == '.' && (letter(after) || after == '*' || after == '/'))
	stray = !opens && !closes && !both && !(spaceBefore && spaceAfter)
	return opens, closes, both, stray
}
