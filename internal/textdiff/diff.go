// Package textdiff compares two texts by lines and marks the changed words inside changed lines.
package textdiff

import (
	"strings"
	"unicode"
)

const (
	Same = ' '
	Del  = '-'
	Add  = '+'
	Skip = '@'
)

type Part struct {
	Text string
	Mark bool
}

type Line struct {
	Op      byte
	Parts   []Part
	Skipped int // unchanged lines folded away, for Skip
}

func (l Line) Kind() string {
	return map[byte]string{Same: "same", Del: "del", Add: "add", Skip: "skip"}[l.Op]
}

func (l Line) Sign() string {
	if l.Op == Del || l.Op == Add {
		return string(l.Op)
	}
	return ""
}

// The limits bound time and memory: both tables are quadratic.
const (
	maxBytes   = 200_000
	lineCells  = 2_000_000
	wordCells  = 1_000_000
	wordBudget = 3_000_000
	context    = 3
	pairAhead  = 4
)

// Lines compares the texts. ok is false when they are too large to compare; no lines and ok — nothing but line endings differs.
func Lines(old, new string) (out []Line, ok bool) {
	if len(old) > maxBytes || len(new) > maxBytes {
		return nil, false
	}
	ops, ok := script(split(old), split(new), lineCells)
	if !ok {
		return nil, false
	}
	budget := wordBudget
	changed := false
	for i := 0; i < len(ops); {
		if ops[i].op == Same {
			out = append(out, plain(Same, ops[i].text))
			i++
			continue
		}
		changed = true
		var del, add []string
		for ; i < len(ops) && ops[i].op != Same; i++ {
			if ops[i].op == Del {
				del = append(del, ops[i].text)
			} else {
				add = append(add, ops[i].text)
			}
		}
		out = append(out, hunk(del, add, &budget)...)
	}
	if !changed {
		return nil, true
	}
	return fold(out), true
}

func split(s string) []string {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func plain(op byte, text string) Line { return Line{Op: op, Parts: []Part{{Text: text}}} }

func hunk(del, add []string, budget *int) []Line {
	d := make([]Line, len(del))
	a := make([]Line, len(add))
	for i, s := range del {
		d[i] = plain(Del, s)
	}
	for i, s := range add {
		a[i] = plain(Add, s)
	}
	next := 0
	for i := range del {
		for j := next; j < len(add) && j < next+pairAhead; j++ {
			if x, y, alike := words(del[i], add[j], budget); alike {
				d[i].Parts, a[j].Parts, next = x, y, j+1
				break
			}
		}
	}
	return append(d, a...)
}

// words marks what differs between two lines; alike is false when too little is common to call one the edit of the other.
func words(old, new string, budget *int) (x, y []Part, alike bool) {
	a, b := tokens(old), tokens(new)
	limit := min(wordCells, *budget)
	ops, ok := script(a, b, limit)
	if !ok {
		return nil, nil, false
	}
	*budget -= min(len(a)*len(b), limit)
	common := 0
	for _, o := range ops {
		if o.op == Same {
			common += len(strings.TrimSpace(o.text))
		}
	}
	if common*3 < max(solid(old), solid(new)) {
		return nil, nil, false
	}
	for _, o := range ops {
		if o.op != Add {
			x = join(x, o.text, o.op == Del)
		}
		if o.op != Del {
			y = join(y, o.text, o.op == Add)
		}
	}
	return x, y, true
}

func solid(s string) int {
	n := 0
	for _, f := range strings.Fields(s) {
		n += len(f)
	}
	return n
}

func join(p []Part, text string, mark bool) []Part {
	if n := len(p); n > 0 && p[n-1].Mark == mark {
		p[n-1].Text += text
		return p
	}
	return append(p, Part{Text: text, Mark: mark})
}

// tokens are words, runs of spaces and single other signs.
func tokens(s string) []string {
	class := func(r rune) int {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_':
			return 1
		case unicode.IsSpace(r):
			return 2
		}
		return 0
	}
	var out []string
	start, last := 0, -1
	for i, r := range s {
		c := class(r)
		if i > 0 && (c == 0 || c != last) {
			out = append(out, s[start:i])
			start = i
		}
		last = c
	}
	if s != "" {
		out = append(out, s[start:])
	}
	return out
}

type op struct {
	op   byte
	text string
}

// script is the longest-common-subsequence edit script; deletions go before additions.
func script(a, b []string, cells int) ([]op, bool) {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	x, y := a[head:len(a)-tail], b[head:len(b)-tail]
	n, m := len(x), len(y)
	if n > 0 && m > 0 && n > cells/m {
		return nil, false
	}
	// t[i][j] — the length common to x[i:] and y[j:]
	t := make([]int32, (n+1)*(m+1))
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				t[at(i, j)] = t[at(i+1, j+1)] + 1
			} else {
				t[at(i, j)] = max(t[at(i+1, j)], t[at(i, j+1)])
			}
		}
	}
	out := make([]op, 0, head+n+m+tail)
	for _, s := range a[:head] {
		out = append(out, op{Same, s})
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			out = append(out, op{Same, x[i]})
			i, j = i+1, j+1
		case i < n && (j == m || t[at(i+1, j)] >= t[at(i, j+1)]):
			out = append(out, op{Del, x[i]})
			i++
		default:
			out = append(out, op{Add, y[j]})
			j++
		}
	}
	for _, s := range a[len(a)-tail:] {
		out = append(out, op{Same, s})
	}
	return out, true
}

// fold keeps a few unchanged lines around each change.
func fold(lines []Line) []Line {
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Op != Same {
			for j := max(0, i-context); j <= min(len(lines)-1, i+context); j++ {
				keep[j] = true
			}
		}
	}
	var out []Line
	for i := 0; i < len(lines); {
		if keep[i] {
			out = append(out, lines[i])
			i++
			continue
		}
		j := i
		for j < len(lines) && !keep[j] {
			j++
		}
		// a fold of one line takes as much room as the line
		if j-i == 1 {
			out = append(out, lines[i])
		} else {
			out = append(out, Line{Op: Skip, Skipped: j - i})
		}
		i = j
	}
	return out
}
