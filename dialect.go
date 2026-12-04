package main

// Шов между Postgres и SQLite (DOSKA-125, решение владельца — DOSKA-75, комментарий 2821).
//
// Postgres — основной бэкенд, SQLite — лёгкий локальный режим: ответы одни и те же, скорость не
// обещана. Выбор — по DATABASE_URL (main.go). Устроено в три слоя; новое решение — в слой по этой лесенке:
//
//  1. Общий код запросов (~95 %: задачи, списки, связи, спринты, журнал). Пишется один раз на общем
//     подмножестве SQL с ? в качестве параметров: RETURNING id, ON CONFLICT DO NOTHING, IS DISTINCT FROM,
//     булев флаг без "= 1", COALESCE(t.project, ''). Не писать: LastInsertId, INSERT OR IGNORE, strftime,
//     GLOB, SUM(bool). Расхождение, которое прячется ниже запроса (плейсхолдеры, формат времени строкой),
//     решается в драйвере (pgdriver.go), а не в запросах.
//  2. dialect — мелкие расхождения фрагментом строки без аргументов: concatDistinct, pos, noProject, byteOrder.
//     Добавляйте метод, когда различается одно выражение и аргументы те же.
//  3. Features — когда различаются SQL и аргументы целиком (jsonb @> против json_extract, strpos/pg_trgm
//     против LIKE/FTS5, upsert, отчёты): сигнатуры (sql, args), по реализации на бэкенд. Добавляйте метод,
//     когда обоим бэкендам нужен свой текст запроса. Обе реализации обязаны отвечать одинаково (сверка
//     бэкендов — DOSKA-130).
//
// Postgres-специфичный SQL целиком (оператор jsonb ?, ?|, ?&) пишется на родном синтаксисе с маркером
// pgNative первым в тексте и параметрами $n: драйвер такой запрос не переписывает. Фрагмент, который
// встраивается в общий запрос, маркера не имеет и пишется с ?.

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
	// byteOrder — текстовое выражение в ORDER BY с побайтовым порядком, как в SQLite (BINARY): у Postgres
	// порядок текста иначе берётся из локали базы (en_US игнорирует дефис и регистр), и ответ расходился бы.
	// Порядок кодовых точек у UTF-8 и побайтового совпадает.
	byteOrder(expr string) string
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
func (sqliteDialect) byteOrder(expr string) string { return expr }

type pgDialect struct{}

func (pgDialect) name() string { return "postgres" }

// LIKE по нижнему регистру, а не strpos: только LIKE/ILIKE умеют ходить в GIN-индекс pg_trgm
// (миграция №3: tasks.search, ulower(title), ulower(description)). Регистр уже снят с обеих сторон, так что
// ILIKE не нужен; шаблон короче трёх символов индекс не использует и идёт последовательным чтением —
// ответ тот же. Строку ищет LIKE ... ESCAPE, как в SQLite: ответы побайтно одни.
func (pgDialect) textMatch(col, v string) (string, []any) {
	return col + ` LIKE ? ESCAPE '\'`, []any{"%" + likeEscape(v) + "%"}
}
func (pgDialect) concatDistinct(expr string) string {
	return "string_agg(DISTINCT " + expr + ", ',')"
}
func (pgDialect) pos(sub, str string) string { return "strpos(" + str + ", " + sub + ")" }
func (pgDialect) byteOrder(expr string) string { return expr + ` COLLATE "C"` }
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
