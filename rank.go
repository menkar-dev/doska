package main

// Ранг бэклога — строка, а не номер: перенос задачи пишет одну строку, а не
// перенумеровывает весь список. Ключи сравниваются побайтово (так же их
// сравнивает SQLite в ORDER BY), алфавит — base36 в порядке ASCII.
//
// Алгоритм — дробная индексация: между любыми двумя ключами a < b всегда есть
// ключ, и mid его находит. Ключи никогда не кончаются на '0' — иначе "a" и "a0"
// были бы разными строками с одинаковым «числом», и между ними ничего бы не
// поместилось.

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
