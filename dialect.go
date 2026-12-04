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

type sqliteDialect struct{}

func (sqliteDialect) name() string { return "sqlite" }
func (sqliteDialect) concatDistinct(expr string) string {
	return "group_concat(DISTINCT " + expr + ")"
}
func (sqliteDialect) pos(sub, str string) string { return "instr(" + str + ", " + sub + ")" }
func (sqliteDialect) noProject(p string) any     { return p }

type pgDialect struct{}

func (pgDialect) name() string { return "postgres" }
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
