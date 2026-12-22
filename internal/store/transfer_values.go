package store

// Значения при переносе SQLite → Postgres: проверка и приведение значения источника к тексту,
// который разберёт Postgres, и единый вид обеих сторон для сверки.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// xferTypes — типы колонок Postgres, которые перенос умеет; новый тип в схеме — отказ, а не догадка.
var xferTypes = map[string]bool{
	"text": true, "integer": true, "bigint": true, "boolean": true, "double precision": true,
	"timestamp with time zone": true, "date": true, "jsonb": true,
}

const xferTimeLayout = "2006-01-02T15:04:05.000000Z"

// liteTimeLayouts — в каком виде момент мог лечь в SQLite: запись доски, затем варианты ISO и
// datetime('now'); строка без зоны — UTC.
var liteTimeLayouts = []string{TimeLayout, time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999"}

// liteValue проверяет значение SQLite под тип колонки Postgres и отдаёт его текстом; nil — NULL.
// Строгость намеренная: значение, которое Postgres понял бы иначе, чем доска, — ошибка с адресом.
func liteValue(typ string, v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	var s string
	switch typ {
	case "text":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%T in a text column", v)
		}
		if !utf8.ValidString(str) {
			return nil, fmt.Errorf("text is not valid UTF-8: %.40q", str)
		}
		if strings.ContainsRune(str, 0) {
			return nil, fmt.Errorf("text contains a NUL byte: %.40q", str)
		}
		s = str
	case "integer", "bigint":
		n, ok := v.(int64)
		if !ok {
			return nil, fmt.Errorf("%v (%T) in an integer column", v, v)
		}
		if typ == "integer" && (n > math.MaxInt32 || n < math.MinInt32) {
			return nil, fmt.Errorf("%d does not fit integer", n)
		}
		s = strconv.FormatInt(n, 10)
	case "boolean":
		n, ok := v.(int64)
		if !ok || (n != 0 && n != 1) {
			return nil, fmt.Errorf("%v (%T) in a flag column, 0 or 1 expected", v, v)
		}
		s = strconv.FormatInt(n, 10)
	case "double precision":
		switch n := v.(type) {
		case float64:
			s = strconv.FormatFloat(n, 'g', -1, 64)
		case int64:
			s = strconv.FormatInt(n, 10)
		default:
			return nil, fmt.Errorf("%v (%T) in a number column", v, v)
		}
	case "timestamp with time zone":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%v (%T) in a moment column", v, v)
		}
		t, err := parseLiteTime(str)
		if err != nil {
			return nil, err
		}
		s = t.Format(xferTimeLayout)
	case "date":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%v (%T) in a date column", v, v)
		}
		if _, err := time.Parse(DateLayout, str); err != nil {
			return nil, fmt.Errorf("%q is not a date YYYY-MM-DD", str)
		}
		s = str
	case "jsonb":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%T in a JSON column", v)
		}
		if _, err := canonJSON(str); err != nil {
			return nil, fmt.Errorf("invalid JSON %.40q: %v", str, err)
		}
		s = str
	default:
		return nil, fmt.Errorf("unknown Postgres type %q", typ)
	}
	return &s, nil
}

func parseLiteTime(s string) (time.Time, error) {
	for _, l := range liteTimeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			// timestamptz хранит микросекунды и округляет, а не отбрасывает.
			return t.UTC().Round(time.Microsecond), nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a moment the transfer recognises", s)
}

// pgTextExpr — выражение, читающее колонку Postgres текстом того же вида, что отдаёт liteValue.
func pgTextExpr(typ, col string) string {
	switch typ {
	case "text":
		return col
	case "boolean":
		return `CASE WHEN ` + col + ` THEN '1' WHEN NOT ` + col + ` THEN '0' END`
	case "timestamp with time zone":
		return `to_char(` + col + ` AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`
	default:
		return col + `::text`
	}
}

// normalize приводит текст значения любой из сторон к виду для сверки: у JSON и дробных чисел
// запись в базах разная при равном значении.
func normalize(typ, s string) (string, error) {
	switch typ {
	case "jsonb":
		return canonJSON(s)
	case "double precision":
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return "", err
		}
		return strconv.FormatFloat(f, 'g', -1, 64), nil
	}
	return s, nil
}

// canonJSON — JSON с отсортированными ключами и числами в одном виде: jsonb не хранит ни порядок
// ключей, ни пробелы, ни запись числа.
func canonJSON(s string) (string, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	if dec.More() {
		return "", fmt.Errorf("trailing data after the JSON value")
	}
	var b bytes.Buffer
	if err := writeCanon(&b, v); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeCanon(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			if err := writeCanon(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanon(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case json.Number:
		if n, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			b.WriteString(strconv.FormatInt(n, 10))
			return nil
		}
		f, err := x.Float64()
		if err != nil {
			return err
		}
		b.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
	default:
		eb, err := json.Marshal(x)
		if err != nil {
			return err
		}
		b.Write(eb)
	}
	return nil
}
