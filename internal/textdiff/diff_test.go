package textdiff

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// show writes a diff the short way: the sign, the line with marked words in brackets.
func show(t *testing.T, old, new string) string {
	t.Helper()
	lines, ok := Lines(old, new)
	if !ok {
		return "too large"
	}
	var out []string
	for _, l := range lines {
		if l.Op == Skip {
			out = append(out, "@"+strconv.Itoa(l.Skipped))
			continue
		}
		s := string(l.Op)
		for _, p := range l.Parts {
			if p.Mark {
				s += "[" + p.Text + "]"
			} else {
				s += p.Text
			}
		}
		out = append(out, s)
	}
	return strings.Join(out, "|")
}

func TestLines(t *testing.T) {
	for _, c := range []struct{ name, old, new, want string }{
		{"both empty", "", "", ""},
		{"only added", "", "one\ntwo", "+one|+two"},
		{"only removed", "one\ntwo", "", "-one|-two"},
		{"line added", "a\nc", "a\nb\nc", " a|+b| c"},
		{"word", "the red door", "the blue door", "-the [red] door|+the [blue] door"},
		{"cyrillic", "Открыть окно утром", "Открыть дверь утром", "-Открыть [окно] утром|+Открыть [дверь] утром"},
		{"nothing common", "alpha beta", "gamma delta", "-alpha beta|+gamma delta"},
		{"crlf only", "a\r\nb\r\n", "a\nb", ""},
		{"crlf and a change", "a\r\nb", "a\nc", " a|-b|+c"},
		{"html", "<b>x</b>", "<i>x</i>", "-<[b]>x</[b]>|+<[i]>x</[i]>"},
		{"inserted before the changed", "port 80 open", "new note\nport 443 open", "-port [80] open|+new note|+port [443] open"},
	} {
		if got := show(t, c.old, c.new); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFolds(t *testing.T) {
	var a []string
	for i := range 20 {
		a = append(a, "line "+strconv.Itoa(i))
	}
	b := append([]string{}, a...)
	b[10] = "changed"
	want := "@7| line 7| line 8| line 9|-line 10|+changed| line 11| line 12| line 13|@6"
	if got := show(t, strings.Join(a, "\n"), strings.Join(b, "\n")); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestLongLine(t *testing.T) {
	old := strings.Repeat("слово ", 2000) + "конец"
	got := show(t, old, strings.Replace(old, "конец", "финал", 1))
	if !strings.HasSuffix(got, "[финал]") || !strings.Contains(got, "[конец]") {
		t.Errorf("the changed word of a long line is not marked: %.60q … %q", got, got[len(got)-40:])
	}
}

func TestTooLarge(t *testing.T) {
	big := strings.Repeat("x", maxBytes+1)
	if got := show(t, big, "y"); got != "too large" {
		t.Errorf("a huge text: %.40q", got)
	}
	var a, b []string
	for i := range 3000 {
		a, b = append(a, "a"+strconv.Itoa(i)), append(b, "b"+strconv.Itoa(i))
	}
	if got := show(t, strings.Join(a, "\n"), strings.Join(b, "\n")); got != "too large" {
		t.Errorf("thousands of different lines: %.40q", got)
	}
}

// Every changed line pair costs a table of its own; the budget keeps the total down.
func TestBounded(t *testing.T) {
	var a, b []string
	for i := range 700 {
		a = append(a, strings.Repeat("a b ", 30)+strconv.Itoa(i))
		b = append(b, strings.Repeat("c d ", 30)+strconv.Itoa(i))
	}
	start := time.Now()
	show(t, strings.Join(a, "\n"), strings.Join(b, "\n"))
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v", d)
	}
}
