package store

// Шов между Postgres (основной) и SQLite (лёгкий локальный режим): ответы одни и те
// же. Выбор — по DATABASE_URL. Новое расхождение — в слой по лесенке:
//  1. общий код запросов на общем подмножестве SQL с ? (что нельзя писать — docs/backends.md);
//     то, что прячется ниже запроса (плейсхолдеры, формат времени), решает драйвер (pgdriver.go);
//  2. dialect — одно выражение, аргументы те же;
//  3. Features — SQL и аргументы разные; обе реализации обязаны отвечать одинаково.
//
// Postgres-специфичный запрос целиком пишется с маркером pgNative первым и параметрами
// $n: драйвер его не переписывает. Фрагмент в общем запросе — без маркера и с ?.

import (
	"context"
	"database/sql"
	"strings"
)

type Dialect interface {
	name() string
	// ConcatDistinct — строка из различных значений выражения через запятую.
	ConcatDistinct(expr string) string
	// pos — позиция (с 1, 0 — нет) подстроки sub в строке str.
	pos(sub, str string) string
	// noProject — значение колонки tasks.project: «нет проекта» в SQLite — пустая
	// строка (колонка NOT NULL), в Postgres — NULL (иначе внешнему ключу на
	// projects нечего указывать).
	noProject(p string) any
	// ByteOrder — выражение ORDER BY с побайтовым порядком, как в SQLite: у Postgres порядок текста
	// берётся из локали базы, и ответ расходился бы.
	ByteOrder(expr string) string
	// ChecklistPending — «в списке field задачи есть неотмеченный обязательный пункт», checklistAny —
	// «в списке есть пункты». field — ключ поля из fields, его можно вставлять в текст запроса.
	ChecklistPending(field string) string
	ChecklistAny(field string) string
}

// Features — шов для возможностей, которые у бэкендов различаются целиком: другой SQL и
// аргументы, сигнатуры (sql, args). Обе реализации обязаны отвечать одинаково, но не обязаны
// быть одинаково быстрыми.
type Features interface {
	// beginWrite открывает транзакцию записи: писатели идут строго по одному.
	beginWrite(ctx context.Context, db *sql.DB) (*sql.Tx, error)
}

type sqliteDialect struct{}

func (sqliteDialect) name() string { return "sqlite" }

// Единственное соединение пула плюс s.mu дают порядок записи; отдельной блокировки не нужно.
func (sqliteDialect) beginWrite(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, nil)
}

func (sqliteDialect) ConcatDistinct(expr string) string {
	return "group_concat(DISTINCT " + expr + ")"
}

func (sqliteDialect) pos(sub, str string) string { return "instr(" + str + ", " + sub + ")" }

func (sqliteDialect) noProject(p string) any { return p }

func (sqliteDialect) ByteOrder(expr string) string { return expr }

func (sqliteDialect) ChecklistPending(field string) string {
	return `(json_type(t.custom, '$.` + field + `') = 'array' AND EXISTS (SELECT 1 FROM json_each(t.custom, '$.` + field +
		`') j WHERE json_extract(j.value, '$.required') = 1 AND COALESCE(json_extract(j.value, '$.done'), 0) != 1))`
}

func (sqliteDialect) ChecklistAny(field string) string {
	return `(json_type(t.custom, '$.` + field + `') = 'array' AND json_array_length(t.custom, '$.` + field + `') > 0)`
}

type pgDialect struct{}

func (pgDialect) name() string { return "postgres" }

func (pgDialect) ConcatDistinct(expr string) string {
	return "string_agg(DISTINCT " + expr + ", ',')"
}

func (pgDialect) pos(sub, str string) string { return "strpos(" + str + ", " + sub + ")" }

func (pgDialect) ByteOrder(expr string) string { return expr + ` COLLATE "C"` }

func (pgDialect) ChecklistPending(field string) string {
	return `(jsonb_typeof(t.custom -> '` + field + `') = 'array' AND EXISTS (SELECT 1 FROM jsonb_array_elements(t.custom -> '` + field +
		`') j WHERE (j ->> 'required') = 'true' AND COALESCE(j ->> 'done', 'false') <> 'true'))`
}

func (pgDialect) ChecklistAny(field string) string {
	return `(jsonb_typeof(t.custom -> '` + field + `') = 'array' AND jsonb_array_length(t.custom -> '` + field + `') > 0)`
}

func (pgDialect) noProject(p string) any {
	if p == "" {
		return nil
	}
	return p
}

// execer — то, чем выполняют вставку: транзакция или база.
type execer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func StringList(ctx context.Context, q Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// InsertID вставляет строку и возвращает её id. RETURNING есть и в SQLite (3.35+), и в Postgres,
// а LastInsertId у pgx нет.
func InsertID(ctx context.Context, x execer, query string, args ...any) (int64, error) {
	var id int64
	err := x.QueryRowContext(ctx, strings.TrimRight(query, "; \n\t")+" RETURNING id", args...).Scan(&id)
	return id, err
}
