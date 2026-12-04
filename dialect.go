package main

// Шов между SQLite и Postgres (DOSKA-125).
//
// Форма абстракции — не интерфейс на полторы сотни методов репозитория, а один код запросов
// на общем подмножестве SQL плюс маленький dialect для расхождений. Расхождений мало, и они
// трёх видов:
//
//  1. то, что общий SQL выражает одинаково, — выражено одинаково и написано один раз: RETURNING id
//     вместо LastInsertId, ON CONFLICT DO NOTHING вместо INSERT OR IGNORE, IS DISTINCT FROM вместо
//     IS NOT, булев флаг без «= 1», NULLIF/COALESCE для «нет проекта»;
//  2. то, что решается ниже запроса, — в драйвере (pgdriver.go): плейсхолдеры ?→$n, моменты и даты
//     читаются строками прежнего формата, как в SQLite; код запросов об этом не знает;
//  3. то, что выражается по-разному, — методы dialect: фрагмент SQL (group_concat против string_agg,
//     instr против strpos), открытие базы, схема, режим записи. Там, где фрагмента мало, у метода
//     две реализации (OpenStore против openPG, write()).
//
// Выбор бэкенда — по DATABASE_URL (main.go): задан — Postgres, пуст — файл SQLite.

import (
	"context"
	"database/sql"
	"strings"
)

type dialect interface {
	name() string
	// concatDistinct — строка из различных значений выражения через запятую.
	concatDistinct(expr string) string
	// pos — позиция (с 1, 0 — нет) подстроки sub в строке str.
	pos(sub, str string) string
	// noProject — значение колонки tasks.project: «нет проекта» в SQLite — пустая строка (колонка NOT NULL),
	// в Postgres — NULL (иначе внешнему ключу на projects нечего указывать). Читается обратно через
	// COALESCE(t.project, '') — в обоих.
	noProject(p string) any
}

// Features — маленький явный шов для возможностей, которые у бэкендов разные не фрагментом, а целиком:
// другой текст SQL и другие аргументы. Сигнатуры — (sql, args): фрагмент встраивается в общий запрос
// и пишется с ? (маркера pgNative у него нет; родной $n — только у запроса целиком). Растёт по
// необходимости, пока в нём то, что уже различается: транзакция записи и условие текстового поиска.
// Следующие — условие и порядок по кастомному полю (jsonb @> / json_extract), upsert, аналитика.
// Обе реализации обязаны отвечать одинаково (сверка — DOSKA-130), но не обязаны быть одинаково быстрыми.
type Features interface {
	// beginWrite открывает транзакцию записи: писатели идут строго по одному.
	beginWrite(ctx context.Context, db *sql.DB) (*sql.Tx, error)
	// textMatch — условие «col содержит v»; и col (в нижнем регистре), и v приходят в нижнем регистре.
	textMatch(col, v string) (string, []any)
}

type sqliteDialect struct{}

func (sqliteDialect) name() string { return "sqlite" }

// Единственное соединение пула плюс s.mu дают порядок записи; отдельной блокировки не нужно.
func (sqliteDialect) beginWrite(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, nil)
}

func (sqliteDialect) textMatch(col, v string) (string, []any) {
	return col + ` LIKE ? ESCAPE '\'`, []any{"%" + likeEscape(v) + "%"}
}
func (sqliteDialect) concatDistinct(expr string) string {
	return "group_concat(DISTINCT " + expr + ")"
}
func (sqliteDialect) pos(sub, str string) string { return "instr(" + str + ", " + sub + ")" }
func (sqliteDialect) noProject(p string) any     { return p }

type pgDialect struct{}

func (pgDialect) name() string { return "postgres" }

// Подстрока без LIKE: ни экранирования, ни ESCAPE; под pg_trgm (DOSKA-126) заменяется здесь же.
func (pgDialect) textMatch(col, v string) (string, []any) {
	return "strpos(" + col + ", ?) > 0", []any{v}
}
func (pgDialect) concatDistinct(expr string) string {
	return "string_agg(DISTINCT " + expr + ", ',')"
}
func (pgDialect) pos(sub, str string) string { return "strpos(" + str + ", " + sub + ")" }
func (pgDialect) noProject(p string) any {
	if p == "" {
		return nil
	}
	return p
}

// execer — то, чем выполняют вставку: транзакция или база.
type execer interface {
	QueryRow(query string, args ...any) *sql.Row
}

// insertID вставляет строку и возвращает её id. RETURNING есть и в SQLite (3.35+), и в Postgres,
// а LastInsertId у pgx нет.
func insertID(x execer, query string, args ...any) (int64, error) {
	var id int64
	err := x.QueryRow(strings.TrimRight(query, "; \n\t")+" RETURNING id", args...).Scan(&id)
	return id, err
}
