package sqlq_test

import (
	"database/sql"
	"fmt"
	"reflect"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/menkar-dev/doska/internal/sqlq"
)

func ExampleConst() {
	f := sqlq.Cat(sqlq.Const(`SELECT 1 WHERE x IN (`), sqlq.In([]string{"a", "b"}), sqlq.Const(`)`))
	fmt.Println(f.SQL(), f.Args())
	// Output: SELECT 1 WHERE x IN (?,?) [a b]
}

func TestPlaceholders(t *testing.T) {
	f := sqlq.Join(` AND `, sqlq.Cat(sqlq.Const(`a = `), sqlq.Arg(1)), sqlq.Cat(sqlq.Const(`b IN (`), sqlq.In([]int{2, 3}), sqlq.Const(`)`)))
	if got, want := f.SQL(), `a = ? AND b IN (?,?)`; got != want {
		t.Errorf("sql %q, ждали %q", got, want)
	}
	if !reflect.DeepEqual(f.Args(), []any{1, 2, 3}) {
		t.Errorf("args %v", f.Args())
	}
	if e := sqlq.In([]string(nil)); e.SQL() != "" || len(e.Args()) != 0 {
		t.Errorf("пустой список: %q %v", e.SQL(), e.Args())
	}
	f.Args()[0] = 99
	if f.Args()[0] != 1 {
		t.Error("Args отдаёт внутренний слайс")
	}
}

func TestSQLite(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := sqlq.Cat(sqlq.Const(`SELECT COUNT(*) FROM (SELECT 1 AS v UNION SELECT 2 UNION SELECT 3) WHERE v IN (`), sqlq.In([]int{1, 3}), sqlq.Const(`) AND v <> `), sqlq.Arg(3))
	var n int
	if err := db.QueryRow(f.SQL(), f.Args()...).Scan(&n); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}
