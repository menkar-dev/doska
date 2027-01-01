package issue

import "strings"

// Keys compare bytewise, like ORDER BY … COLLATE "C". A key never ends in '0', or nothing would fit between
// "a" and "a0".

const rankDigits = "0123456789abcdefghijklmnopqrstuvwxyz"

func rankDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	}
	return 0
}

// An empty a is the start of the list, an empty b the end; a < b when both are set.
func RankBetween(a, b string) string {
	if b != "" {
		// a is padded with zeros on the right
		n := 0
		for n < len(b) {
			ca := byte('0')
			if n < len(a) {
				ca = a[n]
			}
			if ca != b[n] {
				break
			}
			n++
		}
		if n > 0 {
			rest := ""
			if n < len(a) {
				rest = a[n:]
			}
			return b[:n] + RankBetween(rest, b[n:])
		}
	}
	da := 0
	if a != "" {
		da = rankDigit(a[0])
	}
	db := len(rankDigits)
	if b != "" {
		db = rankDigit(b[0])
	}
	if db-da > 1 {
		return string(rankDigits[(da+db)/2])
	}
	// The digits are adjacent: if b has a tail, its first digit is already greater than a.
	if b != "" && len(b) > 1 {
		return b[:1]
	}
	rest := ""
	if len(a) > 1 {
		rest = a[1:]
	}
	return string(rankDigits[da]) + RankBetween(rest, "")
}

const RankMaxLen = 16

const RankAppendWidth = 4

// +1 in the last digit ("hxz" to "hy") instead of halving towards the end, so keys do not grow on every append.
func RankAfter(a string) string {
	if a == "" {
		return RankBetween("", "")
	}
	// Padded with zeros, or keys would hit "z" after 18 appends.
	b := []byte(a)
	for len(b) < RankAppendWidth {
		b = append(b, '0')
	}
	for i := len(b) - 1; i >= 0; i-- {
		if d := rankDigit(b[i]); d < len(rankDigits)-1 {
			b[i] = rankDigits[d+1]
			return string(b[:i+1])
		}
	}
	return a + "1"
}

// Gaps of at least 4 in the lower half of the space, which leaves room for appends.
func SpacedRanks(n int) []string {
	w, span := 1, int64(len(rankDigits))
	for span < 8*int64(n+1) && w < 12 {
		w++
		span *= int64(len(rankDigits))
	}
	step := span / int64(2*(n+1))
	out := make([]string, n)
	for i := range out {
		v := int64(i+1) * step
		b := make([]byte, w)
		for j := w - 1; j >= 0; j-- {
			b[j] = rankDigits[v%int64(len(rankDigits))]
			v /= int64(len(rankDigits))
		}
		out[i] = strings.TrimRight(string(b), "0")
	}
	return out
}

func RankOverflow(rank string) bool { return len(rank) > RankMaxLen }
