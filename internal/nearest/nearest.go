// Package nearest finds the right word for a misspelled one.
package nearest

import (
	"sort"
	"strings"
)

// Words gives at most most of words that s may be a slip of, the closest first; case does not count.
func Words(s string, words []string, most int) []string {
	ls := []rune(strings.ToLower(s))
	limit := 1
	switch {
	case len(ls) >= 10:
		limit = 3
	case len(ls) >= 5:
		limit = 2
	}
	type hit struct {
		w string
		d int
	}
	var hits []hit
	seen := map[string]bool{}
	for _, w := range words {
		lw := []rune(strings.ToLower(w))
		if seen[string(lw)] {
			continue
		}
		seen[string(lw)] = true
		d := distance(ls, lw)
		if d > 0 && d <= limit && d < len(ls) {
			hits = append(hits, hit{w, d})
		} else if len(ls) >= 4 && len(lw) > len(ls) && strings.HasPrefix(string(lw), string(ls)) {
			hits = append(hits, hit{w, limit + 1})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].d < hits[j].d })
	var out []string
	for _, h := range hits {
		if len(out) < most && h.d <= hits[0].d+1 {
			out = append(out, h.w)
		}
	}
	return out
}

// Damerau-Levenshtein: two neighbouring letters swapped are one edit.
func distance(a, b []rune) int {
	if d := len(a) - len(b); d > 3 || d < -3 {
		return 4
	}
	var prev2 []int
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev = prev, cur
	}
	return prev[len(b)]
}
