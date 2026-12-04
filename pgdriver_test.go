package main

import (
	"database/sql/driver"
	"io"
	"testing"
	"time"
)

func TestRebind(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"без параметров", `SELECT 1`, `SELECT 1`},
		{"голые", `SELECT a FROM t WHERE x = ? AND y = ?`, `SELECT a FROM t WHERE x = $1 AND y = $2`},
		{"нумерованные и повтор", `WHERE a = ?1 OR b = ?1 OR c = ?2`, `WHERE a = $1 OR b = $1 OR c = $2`},
		{"голый после нумерованного", `WHERE a = ?2 AND b = ?`, `WHERE a = $2 AND b = $3`},
		{"в строке", `SELECT '?' || ?`, `SELECT '?' || $1`},
		{"удвоенная кавычка", `SELECT 'it''s ?', ?`, `SELECT 'it''s ?', $1`},
		{"в идентификаторе", `SELECT "a?b" FROM t WHERE x = ?`, `SELECT "a?b" FROM t WHERE x = $1`},
		{"построчный комментарий", "SELECT ? -- как ли ?\n, ?", "SELECT $1 -- как ли ?\n, $2"},
		{"блочный комментарий", `SELECT /* ? */ ?`, `SELECT /* ? */ $1`},
		{"долларовые кавычки", `SELECT $$ ? $$, ?`, `SELECT $$ ? $$, $1`},
		{"экранированный вопрос", `SELECT a ?? 'k', ?`, `SELECT a ? 'k', $1`},
		{"родной SQL: jsonb ?", `/*pg*/ SELECT 1 FROM t WHERE custom ? 'k' AND id = $1`, `/*pg*/ SELECT 1 FROM t WHERE custom ? 'k' AND id = $1`},
		{"родной SQL: ?| и ?&", "\n\t/*pg*/ SELECT custom ?| array['a'] AND custom ?& array['b'] FROM t", "\n\t/*pg*/ SELECT custom ?| array['a'] AND custom ?& array['b'] FROM t"},
		{"маркер не первым — обычный путь", `SELECT 1 /*pg*/ WHERE x = ?`, `SELECT 1 /*pg*/ WHERE x = $1`},
	}
	for _, c := range cases {
		if got := rebind(c.in); got != c.want {
			t.Errorf("%s: rebind(%q) = %q, ждали %q", c.name, c.in, got, c.want)
		}
	}
}

// fakeRows — строки результата pgx: типы колонок и значения как отдаёт stdlib.
type fakeRows struct {
	types []string
	rows  [][]driver.Value
	i     int
}

func (f *fakeRows) Columns() []string { return make([]string, len(f.types)) }
func (f *fakeRows) Close() error      { return nil }
func (f *fakeRows) Next(dest []driver.Value) error {
	if f.i >= len(f.rows) {
		return io.EOF
	}
	copy(dest, f.rows[f.i])
	f.i++
	return nil
}
func (f *fakeRows) ColumnTypeDatabaseTypeName(i int) string { return f.types[i] }

func TestPGRowsFormats(t *testing.T) {
	zone := time.FixedZone("x", 5*3600)
	at := time.Date(2026, 12, 4, 16, 47, 16, 903456000, zone) // 11:47:16.903456 UTC
	day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	r := newPGRows(&fakeRows{
		types: []string{"TIMESTAMPTZ", "DATE", "TIMESTAMPTZ", "INT8", "BOOL"},
		rows:  [][]driver.Value{{at, day, nil, int64(7), true}},
	})
	dest := make([]driver.Value, 5)
	if err := r.Next(dest); err != nil {
		t.Fatal(err)
	}
	if dest[0] != "2026-12-04T11:47:16.903Z" { // миллисекунды, UTC, как timeLayout
		t.Errorf("момент: %v", dest[0])
	}
	if dest[1] != "2026-12-04" {
		t.Errorf("день: %v", dest[1])
	}
	if dest[2] != nil || dest[3] != int64(7) || dest[4] != true {
		t.Errorf("NULL и числа проходят как есть: %v", dest[2:])
	}
	if tn, ok := r.(driver.RowsColumnTypeDatabaseTypeName); !ok || tn.ColumnTypeDatabaseTypeName(1) != "DATE" {
		t.Error("имя типа колонки должно пробрасываться")
	}
}
