package store

import "strings"

// Ранг бэклога — base36-строка: перенос пишет одну строку, а не перенумеровывает
// список. Ключи сравниваются побайтово, как в ORDER BY SQLite. Ключ никогда не
// кончается на '0': иначе между "a" и "a0" ничего не поместилось бы.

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

// rankBetween возвращает ключ строго между a и b. Пустой a — «начало списка»,
// пустой b — «конец списка». Требует a < b, когда оба непусты.
func rankBetween(a, b string) string {
	if b != "" {
		// Общий префикс (a дополняется нулями справа) переносится как есть.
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
			return b[:n] + rankBetween(rest, b[n:])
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
	// Цифры соседние: если у b есть хвост, его первая цифра уже больше a.
	if b != "" && len(b) > 1 {
		return b[:1]
	}
	rest := ""
	if len(a) > 1 {
		rest = a[1:]
	}
	return string(rankDigits[da]) + rankBetween(rest, "")
}

// rankMaxLen — длина ключа, после которой ранги всей доски пересчитываются заново
// (rebalanceTx).
const rankMaxLen = 16

// rankAppendWidth — минимальная разрядность, в которой rankAfter прибавляет единицу.
const rankAppendWidth = 4

// rankAfter — ключ для конца списка: не середина до «бесконечности», а +1 в последнем разряде
// с переносом ("hxz" → "hy"), чтобы ключ не рос на каждом добавлении.
func rankAfter(a string) string {
	if a == "" {
		return rankBetween("", "")
	}
	// Короткий ключ сначала дополняется нулями до rankAppendWidth: "h" + 1 — это "i", и через 18
	// добавлений ключи упёрлись бы в "z"; "h000" + 1 — "h001".
	b := []byte(a)
	for len(b) < rankAppendWidth {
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

// spacedRanks — n ключей одинаковой длины с равными промежутками (не меньше
// 4) в нижней половине пространства: между соседями снова есть место для
// переносов, а сверху — для добавлений в конец. Хвостовые нули отбрасываются
// (см. инвариант выше) — порядок от этого не меняется.
func spacedRanks(n int) []string {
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
