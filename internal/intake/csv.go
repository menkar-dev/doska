package intake

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Table — прочитанный CSV.
type Table struct {
	Header    []string
	Rows      [][]string
	Delimiter rune
	Encoding  string // EncUTF8 или Enc1251
}

const (
	EncUTF8 = "utf-8"
	Enc1251 = "windows-1251"
)

// Delimiters — разделители, которые распознаются и предлагаются на выбор.
var Delimiters = []rune{',', ';', '\t', '|', '^'}

// ReadOptions — то, что человек поправил вручную; нулевые значения — определить самим.
type ReadOptions struct {
	Delimiter rune
	Encoding  string
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Read разбирает файл. Ошибки не цитируют содержимое файла.
func Read(data []byte, opt ReadOptions) (*Table, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooLarge()
	}
	text, enc, err := decode(data, opt.Encoding)
	if err != nil {
		return nil, err
	}
	// Postgres не принимает NUL в тексте; в настоящем CSV его нет.
	if strings.ContainsRune(text, 0) {
		return nil, i18n.Invalid("err.import.not_text")
	}
	delim := opt.Delimiter
	if delim == 0 {
		delim = detectDelimiter(text)
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.ReuseRecord = false
	t := &Table{Delimiter: delim, Encoding: enc}
	cells := 0
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, i18n.Invalid("err.import.bad_csv", pe.StartLine)
			}
			return nil, i18n.Invalid("err.import.unreadable")
		}
		if len(rec) > MaxColumns {
			return nil, i18n.Invalid("err.import.columns", MaxColumns)
		}
		if cells += len(rec); cells > MaxCells {
			return nil, i18n.Invalid("err.import.cells", MaxCells)
		}
		blank := true
		for _, c := range rec {
			if len(c) > MaxCell {
				return nil, i18n.Invalid("err.import.cell", MaxCell>>10)
			}
			blank = blank && strings.TrimSpace(c) == ""
		}
		switch {
		case blank:
		case t.Header == nil:
			for i := range rec {
				rec[i] = strings.TrimSpace(rec[i])
			}
			t.Header = rec
		default:
			if len(t.Rows) == MaxItems {
				return nil, i18n.Invalid("err.import.rows", MaxItems)
			}
			t.Rows = append(t.Rows, rec)
		}
	}
	if t.Header == nil {
		return nil, i18n.Invalid("err.import.empty")
	}
	if len(t.Rows) == 0 {
		return nil, i18n.Invalid("err.import.no_issues")
	}
	return t, nil
}

// ErrTooLarge — отказ по размеру файла.
func ErrTooLarge() error { return i18n.Invalid("err.import.too_large", MaxBytes>>20) }

// Cell — ячейка; за концом короткой строки пусто.
func (t *Table) Cell(row, col int) string {
	if r := t.Rows[row]; col < len(r) {
		return r[col]
	}
	return ""
}

func decode(data []byte, enc string) (string, string, error) {
	if rest, ok := bytes.CutPrefix(data, utf8BOM); ok && enc != Enc1251 {
		return strings.ToValidUTF8(string(rest), "\uFFFD"), EncUTF8, nil
	}
	// UTF-16 с BOM — не поддерживается: иначе он прочитался бы как windows-1251 мусором.
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		return "", "", i18n.Invalid("err.import.utf16")
	}
	switch enc {
	case EncUTF8:
		return strings.ToValidUTF8(string(data), "\uFFFD"), EncUTF8, nil
	case Enc1251:
		return decode1251(data), Enc1251, nil
	case "":
		if utf8.Valid(data) {
			return string(data), EncUTF8, nil
		}
		return decode1251(data), Enc1251, nil
	}
	return "", "", i18n.Invalid("err.import.encoding")
}

// high1251 — байты 0x80–0xBF windows-1251; выше идёт подряд «А»…«я».
var high1251 = []rune("ЂЃ‚ѓ„…†‡€‰Љ‹ЊЌЋЏђ‘’“”•–—\uFFFD™љ›њќћџ\u00a0ЎўЈ¤Ґ¦§Ё©Є«¬\u00ad®Ї°±Ііґµ¶·ё№є»јЅѕї")

func decode1251(data []byte) string {
	var b strings.Builder
	b.Grow(len(data) * 2)
	for _, c := range data {
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c < 0xC0:
			b.WriteRune(high1251[c-0x80])
		default:
			b.WriteRune(rune(c-0xC0) + 'А')
		}
	}
	return b.String()
}

// detectDelimiter — разделитель, которого больше всего в строке заголовка вне кавычек; ничего — запятая.
func detectDelimiter(text string) rune {
	text = strings.TrimLeft(text, "\r\n")
	count := map[rune]int{}
	quoted := false
	for _, c := range text {
		if c == '"' {
			quoted = !quoted
			continue
		}
		if !quoted {
			if c == '\n' {
				break
			}
			count[c]++
		}
	}
	best := ','
	for _, d := range Delimiters {
		if count[d] > count[best] {
			best = d
		}
	}
	return best
}
