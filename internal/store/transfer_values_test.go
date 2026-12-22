package store

import (
	"strings"
	"testing"
)

func TestLiteValue(t *testing.T) {
	ok := []struct {
		typ  string
		in   any
		want string
	}{
		{"text", "Ёж", "Ёж"},
		{"integer", int64(-7), "-7"},
		{"bigint", int64(1) << 40, "1099511627776"},
		{"boolean", int64(1), "1"},
		{"double precision", 1.5, "1.5"},
		{"double precision", int64(2), "2"},
		{"timestamp with time zone", "2026-12-01T10:00:00.123Z", "2026-12-01T10:00:00.123000Z"},
		{"timestamp with time zone", "2026-12-01 10:00:00", "2026-12-01T10:00:00.000000Z"},
		{"timestamp with time zone", "2026-12-01T15:00:00+05:00", "2026-12-01T10:00:00.000000Z"},
		{"timestamp with time zone", "2026-12-01T10:00:00.1234567Z", "2026-12-01T10:00:00.123457Z"},
		{"date", "2026-02-28", "2026-02-28"},
		{"jsonb", `{"b":1, "a":[true,null]}`, `{"b":1, "a":[true,null]}`},
	}
	for _, c := range ok {
		got, err := liteValue(c.typ, c.in)
		if err != nil || got == nil || *got != c.want {
			t.Errorf("%s %v: %v, %v; ждали %q", c.typ, c.in, got, err, c.want)
		}
	}
	if v, err := liteValue("date", nil); v != nil || err != nil {
		t.Errorf("NULL: %v, %v", v, err)
	}
	bad := []struct {
		typ string
		in  any
	}{
		{"text", []byte("blob")}, {"text", "a\x00b"}, {"text", "\xff\xfe"},
		{"integer", int64(1) << 31}, {"integer", "7"}, {"integer", 1.5},
		{"boolean", int64(2)}, {"boolean", "true"},
		{"double precision", "1.5"},
		{"timestamp with time zone", ""}, {"timestamp with time zone", "вчера"}, {"timestamp with time zone", int64(1700000000)},
		{"date", "2026-02-30"}, {"date", "2026-2-3"}, {"date", ""},
		{"jsonb", "{"}, {"jsonb", `{} {}`}, {"jsonb", ""},
		{"bytea", "x"},
	}
	for _, c := range bad {
		if v, err := liteValue(c.typ, c.in); err == nil {
			t.Errorf("%s %#v принято как %q", c.typ, c.in, *v)
		}
	}
}

// Сверка сравнивает значения, а не запись: jsonb переставляет ключи и переписывает числа.
func TestNormalizeIgnoresNotation(t *testing.T) {
	same := [][3]string{
		{"jsonb", `{"b": 1.0, "a": [1e2, "x", {"k": null}]}`, `{"a": [100, "x", {"k": null}], "b": 1}`},
		{"jsonb", `{"n": 12345678901234567890}`, `{"n":12345678901234567890}`},
		{"double precision", "1e+06", "1000000"},
		{"double precision", "0.1", "0.1"},
		{"text", "как есть", "как есть"},
	}
	for _, c := range same {
		a, err1 := normalize(c[0], c[1])
		b, err2 := normalize(c[0], c[2])
		if err1 != nil || err2 != nil || a != b {
			t.Errorf("%s: %q и %q дали %q и %q (%v, %v)", c[0], c[1], c[2], a, b, err1, err2)
		}
	}
	differ := [][3]string{
		{"jsonb", `{"a": 1}`, `{"a": "1"}`},
		{"jsonb", `[1, 2]`, `[2, 1]`},
		{"jsonb", `{"a": null}`, `{}`},
		{"double precision", "0.1", "0.10000000000000002"},
	}
	for _, c := range differ {
		a, _ := normalize(c[0], c[1])
		b, _ := normalize(c[0], c[2])
		if a == b {
			t.Errorf("%s: %q и %q неразличимы", c[0], c[1], c[2])
		}
	}
}

func TestParentsFirst(t *testing.T) {
	deps := map[string][]string{"tasks": {"projects", "sprints"}, "projects": {"workflows"}, "entries": {"tasks"}, "tree": {"tree"}}
	got, err := parentsFirst([]string{"tree", "entries", "tasks", "sprints", "projects", "workflows"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	pos := map[string]int{}
	for i, n := range got {
		pos[n] = i
	}
	for child, parents := range deps {
		for _, p := range parents {
			if p != child && pos[p] > pos[child] {
				t.Errorf("%s раньше своей цели %s: %v", child, p, got)
			}
		}
	}
	if len(got) != 6 {
		t.Errorf("таблиц %d: %v", len(got), got)
	}
	if _, err := parentsFirst([]string{"a", "b"}, map[string][]string{"a": {"b"}, "b": {"a"}}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("цикл не замечен: %v", err)
	}
}

// Строки с одним содержимым в разном порядке дают одну сумму; правка значения, подмена NULL
// пустой строкой и сдвиг значения между колонками — разные.
func TestRowDigestAndTableSum(t *testing.T) {
	tb := &xferTable{name: "t", cols: []xferCol{{"id", "bigint"}, {"a", "text"}, {"b", "text"}}, pk: []int{0}}
	p := func(s string) *string { return &s }
	sum := func(rows ...xferRow) string {
		m := map[string]string{}
		for _, r := range rows {
			k, d, err := rowDigest(tb, r)
			if err != nil {
				t.Fatal(err)
			}
			m[k] = d
		}
		return tableSum(m)
	}
	r1, r2 := xferRow{p("1"), p("x"), nil}, xferRow{p("2"), p("ab"), p("c")}
	base := sum(r1, r2)
	if sum(r2, r1) != base {
		t.Error("сумма зависит от порядка строк")
	}
	for name, other := range map[string]string{
		"NULL против пустой строки": sum(xferRow{p("1"), p("x"), p("")}, r2),
		"сдвиг между колонками":     sum(r1, xferRow{p("2"), p("a"), p("bc")}),
		"другое значение":           sum(r1, xferRow{p("2"), p("ab"), p("d")}),
		"другой ключ":               sum(r1, xferRow{p("3"), p("ab"), p("c")}),
		"строки не хватает":         sum(r1),
	} {
		if other == base {
			t.Errorf("%s: сумма не изменилась", name)
		}
	}
}
