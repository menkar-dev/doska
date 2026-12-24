//go:build pg

package store

// Тесты базовой схемы Postgres. Без PG_TEST_URL тесты пропускаются.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// pgFreshDB создаёт пустую базу в сервере из PG_TEST_URL и отдаёт соединение с ней.
func pgFreshDB(t *testing.T) *sql.DB {
	t.Helper()
	raw := os.Getenv("PG_TEST_URL")
	if raw == "" {
		t.Skip("PG_TEST_URL не задан: нужен Postgres (scripts/pg-test.sh)")
	}
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatal(err)
	}
	var b [6]byte
	rand.Read(b[:])
	name := "tb_test_" + hex.EncodeToString(b[:])
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		admin.Close()
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("PG_TEST_URL не разбирается") // сама ошибка печатала бы URL вместе с паролем
	}
	u.Path = "/" + name
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`)
		admin.Close()
	})
	return db
}

func pgApplySchema(t *testing.T, db *sql.DB) {
	t.Helper()
	src, err := os.ReadFile("schema_pg.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Без аргументов pgx шлёт простым протоколом — несколько операторов за раз.
	if _, err := db.Exec(string(src)); err != nil {
		t.Fatalf("schema_pg.sql: %v", err)
	}
}

func pgApplyFile(t *testing.T, db *sql.DB, name string) {
	t.Helper()
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(src)); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func pgQueryStrings(t *testing.T, db *sql.DB, q string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// pgCatalog — отпечаток каталога: таблицы, колонки, индексы, ограничения.
func pgCatalog(t *testing.T, db *sql.DB) string {
	t.Helper()
	var parts []string
	parts = append(parts, pgQueryStrings(t, db, `SELECT table_name||'.'||column_name||':'||data_type||':'||is_nullable||':'||is_identity
		FROM information_schema.columns WHERE table_schema='public'`)...)
	parts = append(parts, pgQueryStrings(t, db, `SELECT indexdef FROM pg_indexes WHERE schemaname='public'`)...)
	parts = append(parts, pgQueryStrings(t, db, `SELECT conrelid::regclass||':'||conname||':'||pg_get_constraintdef(oid)
		FROM pg_constraint WHERE connamespace='public'::regnamespace`)...)
	parts = append(parts, pgQueryStrings(t, db, `SELECT viewname||':'||definition FROM pg_views WHERE schemaname='public'`)...)
	return strings.Join(parts, "\n")
}

func pgCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// Схема применяется дважды подряд: второй прогон не падает и ничего не меняет.
func TestPgSchemaIdempotent(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	first := pgCatalog(t, db)
	wf, st := pgCount(t, db, "workflows"), pgCount(t, db, "workflow_statuses")
	if _, err := db.Exec(`INSERT INTO labels(key,name,created_at) VALUES ('keep','keep',now())`); err != nil {
		t.Fatal(err)
	}
	pgApplySchema(t, db)
	if second := pgCatalog(t, db); second != first {
		t.Error("каталог после второго прогона отличается от первого")
	}
	if pgCount(t, db, "workflows") != wf || pgCount(t, db, "workflow_statuses") != st || pgCount(t, db, "flow_rev") != 1 {
		t.Error("повторный прогон размножил начальные данные")
	}
	if pgCount(t, db, "labels") != 1 {
		t.Error("повторный прогон тронул данные")
	}
	// Идентичность workflows не должна отставать от явного id=1 из начальных данных.
	var id int
	if err := db.QueryRow(`INSERT INTO workflows(name,created_at,updated_at) VALUES ('Второй',now(),now()) RETURNING id`).Scan(&id); err != nil || id != 2 {
		t.Errorf("следующий id процесса = %d, %v; ждали 2", id, err)
	}
	// Живая база: процесс переименован, статус удалён, №1 заменён другим, последний
	// процесс удалён.
	for _, q := range []string{
		`INSERT INTO workflows(id,name,is_default,created_at,updated_at) VALUES (5,'Основной',false,now(),now())`,
		`INSERT INTO workflow_statuses(workflow_id,key,label,category,pos) VALUES (5,'ready','Ready','active',0)`,
		`UPDATE workflows SET is_default=false WHERE id=1`,
		`UPDATE workflows SET is_default=true WHERE id=5`,
		`DELETE FROM workflows WHERE id=1`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var seqBefore int
	if err := db.QueryRow(`SELECT nextval(pg_get_serial_sequence('workflows','id'))`).Scan(&seqBefore); err != nil {
		t.Fatal(err)
	}
	pgApplySchema(t, db)
	if n := pgCount(t, db, "workflows WHERE id = 1"); n != 0 {
		t.Error("повторный прогон воскресил процесс №1")
	}
	if n := pgCount(t, db, "workflow_statuses WHERE workflow_id = 5"); n != 1 {
		t.Errorf("статусов процесса №5: %d, ждали 1 (сид не должен трогать живую базу)", n)
	}
	if n := pgCount(t, db, "workflow_statuses WHERE workflow_id = 1"); n != 0 {
		t.Error("повторный прогон воскресил статусы процесса №1")
	}
	var seqAfter int
	if err := db.QueryRow(`SELECT nextval(pg_get_serial_sequence('workflows','id'))`).Scan(&seqAfter); err != nil || seqAfter <= seqBefore {
		t.Errorf("последовательность workflows: было %d, стало %d (%v) — двигать назад нельзя", seqBefore, seqAfter, err)
	}
}

// Осознанные отличия от SQLite v25. Всё остальное обязано совпасть.
var (
	// Таблицы SQLite, которых нет в Postgres.
	pgDroppedTables = map[string]string{}
	// Таблицы Postgres, которых нет в SQLite. Пусто: новые таблицы — позже.
	pgAddedTables = map[string]string{}
	// Строки, а не таблицы: в audit свежей SQLite лежат записи миграций, в Postgres схема их не
	// пишет. Колонки Postgres, которых нет в SQLite.
	pgAddedColumns = map[string]string{}
	// Колонки, у которых nullability другая: SQLite NOT NULL, Postgres NULL.
	pgNullableColumns = map[string]string{}
	// Колонки, у которых DEFAULT другой.
	pgDefaultDiffs = map[string]string{}
	// Внешние ключи SQLite, которых нет в таком виде (они заменены, см. pgAddedFKs).
	pgReplacedFKs = map[string]string{
		"tasks: fix_version->versions(id) n": "заменён составным (fix_version, project) -> versions(id, project): версия — из проекта задачи (триггеры tasks_version_*)",
	}
	// Внешние ключи Postgres, которых нет в SQLite.
	pgAddedFKs = map[string]string{
		"tasks: fix_version,project->versions(id,project) n": "вместо триггеров «версия — из другого проекта»",
	}
	// Индексы Postgres (явные, не от ограничений), которых нет в SQLite.
	pgAddedIndexes = map[string]string{
		"tasks_custom": "GIN jsonb_path_ops по tasks.custom, §4.3",
	}
	// CHECK SQLite, не перенесённые в Postgres (проверяются в TestPgSchemaBehavior): tasks.type,
	// priority, points, value — код проверяет сам; date(x) IS x — тип date; «начало позже срока» —
	// теперь CHECK вместо триггера.
)

// pgExpectedType — таблица соответствия типов SQLite -> Postgres (information_schema data_type).
func pgExpectedType(col, sqliteType string) string {
	switch strings.ToUpper(sqliteType) {
	case "REAL":
		return "double precision"
	case "INTEGER":
		switch col {
		case "is_default", "waits_owner", "queue", "approx":
			return "boolean"
		case "id", "src", "dst", "sprint", "fix_version", "size", "task_id", "entry_id", "workflow_id", "sprint_id", "user_id", "status_id", "requests", "scheme_id", "permission_scheme", "alias_of", "runner_id":
			return "bigint"
		}
		return "integer"
	case "TEXT":
		switch col {
		case "due", "start_date", "end_date", "release_date", "day":
			return "date"
		case "at", "since", "leased_until":
			return "timestamp with time zone"
		}
		if strings.HasSuffix(col, "_at") {
			return "timestamp with time zone"
		}
		if col == "custom" || col == "config" { // JSON-текст в SQLite, jsonb в Postgres
			return "jsonb"
		}
		return "text"
	}
	return "?" + sqliteType
}

type sqliteCol struct {
	name, typ string
	dflt      string // dflt_value как есть; "" — без значения по умолчанию
	notnull   bool
	pk        int
}

// pgNormDefault приводит значение по умолчанию к общему виду. Таблица соответствия выражений:
//
//	SQLite 0 / 1 (флаг)            Postgres false / true
//	SQLite 'x'                     Postgres 'x'::text  (приведение типа отбрасывается)
//	SQLite CURRENT_TIMESTAMP       Postgres now() / CURRENT_TIMESTAMP
//	SQLite 2, 1 (числа)            Postgres 2, 1
func pgNormDefault(v string, isBool bool) string {
	v = strings.TrimSpace(v)
	for _, c := range []string{"::text", "::jsonb", "::character varying"} {
		v = strings.ReplaceAll(v, c, "")
	}
	switch strings.ToLower(v) {
	case "current_timestamp", "now()", "(now())":
		return "now()"
	}
	if isBool {
		switch v {
		case "0":
			return "false"
		case "1":
			return "true"
		}
	}
	return v
}

// pgApplyStandardStep прогоняет шаг №4 (standardWorkflowPG) на базе, куда накатана только schema_pg.sql.
func pgApplyStandardStep(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	err = conn.Raw(func(dc any) error {
		tx, err := dc.(*stdlib.Conn).Conn().Begin(ctx)
		if err != nil {
			return err
		}
		if err := standardWorkflowPG(ctx, tx); err != nil {
			tx.Rollback(ctx)
			return err
		}
		return tx.Commit(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// pgGivenKeys — ключ не выдаёт база: одна строка с id = 1 или id пользователя.
var pgGivenKeys = map[string]bool{"flow_rev": true, "agent_profiles": true, "launch_home": true, "launch_people": true}

func TestPgSchemaMatchesSQLite(t *testing.T) {
	pg := pgFreshDB(t)
	pgApplySchema(t, pg)
	pgApplyStandardStep(t, pg)                          // шаг №4 миграций: та же форма «Standard», что у SQLite №26
	pgApplyFile(t, pg, "schema_pg_005_fields.sql")      // №5: fields, как SQLite №27
	pgApplyFile(t, pg, "schema_pg_006_users.sql")       // №6: users, как SQLite №28
	pgApplyFile(t, pg, "schema_pg_007_events.sql")      // №7: key/args журнала, как SQLite №29
	pgApplyFile(t, pg, "schema_pg_008_status_ids.sql")  // №8: номера статусов, как SQLite №31
	pgApplyFile(t, pg, "schema_pg_009_drop_status.sql") // №9: без текстового статуса, как SQLite №32
	pgApplyFile(t, pg, "schema_pg_010_directory.sql")   // №12: справочник и токены, как SQLite №34
	pgApplyFile(t, pg, "schema_pg_011_roles.sql")       // №14: роли, группы и схемы прав, как SQLite №35
	pgApplyFile(t, pg, "schema_pg_012_demo.sql")        // №16: состояние демо, как SQLite №36
	pgApplyFile(t, pg, "schema_pg_013_member_refs.sql") // №17: участники на внешних ключах, как SQLite №37
	pgApplyFile(t, pg, "schema_pg_014_identities.sql")  // №18: привязки личностей, как SQLite №38
	pgApplyFile(t, pg, "schema_pg_015_agents.sql")      // №19: пул агентов, как SQLite №39
	pgApplyFile(t, pg, "schema_pg_016_runs.sql")        // №20: запуски агентов, как SQLite №40

	// Свежая SQLite-база: все миграции до v25.
	s, err := OpenStore(t.TempDir()+"/model.db", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	lite := s.DB

	liteTables := pgLiteStrings(t, lite, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	pgTables := pgQueryStrings(t, pg, `SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE'`)
	if len(liteTables) < 25 {
		t.Fatalf("модель SQLite: %d таблиц, ждали 25", len(liteTables))
	}
	for _, tb := range liteTables {
		if _, dropped := pgDroppedTables[tb]; !dropped && !pgContains(pgTables, tb) {
			t.Errorf("таблицы %s нет в Postgres", tb)
		}
	}
	for _, tb := range pgTables {
		if !pgContains(liteTables, tb) && pgAddedTables[tb] == "" {
			t.Errorf("в Postgres лишняя таблица %s (нет в SQLite и в списке осознанных отличий)", tb)
		}
	}
	liteViews := pgLiteStrings(t, lite, `SELECT name FROM sqlite_master WHERE type='view'`)
	pgViews := pgQueryStrings(t, pg, `SELECT viewname FROM pg_views WHERE schemaname='public'`)
	if strings.Join(liteViews, ",") != strings.Join(pgViews, ",") {
		t.Errorf("представления: SQLite %v, Postgres %v", liteViews, pgViews)
	}
	for _, v := range pgViews {
		if _, err := pg.Exec(`SELECT * FROM ` + v); err != nil {
			t.Errorf("представление %s не читается: %v", v, err)
		}
		lc := pgLiteStrings0(t, lite, `SELECT name FROM pragma_table_info(?) ORDER BY cid`, v)
		pc := pgQueryStrings0(t, pg, `SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 ORDER BY ordinal_position`, v)
		if strings.Join(lc, ",") != strings.Join(pc, ",") {
			t.Errorf("колонки представления %s: SQLite %v, Postgres %v", v, lc, pc)
		}
	}

	// Триггеры SQLite: каждый обязан быть в карте «куда уедет» (и в шапке
	// schema_pg.sql).
	liteTriggers := pgLiteStrings(t, lite, `SELECT name FROM sqlite_master WHERE type='trigger'`)
	for _, name := range liteTriggers {
		if pgTriggerFate[name] == "" {
			t.Errorf("триггер SQLite %s: нет в pgTriggerFate — решите, куда он уедет, и допишите шапку schema_pg.sql", name)
		}
	}
	for name := range pgTriggerFate {
		if !pgContains(liteTriggers, name) {
			t.Errorf("pgTriggerFate: триггера %s в SQLite больше нет", name)
		}
	}
	if head := pgSchemaHeader(t); head != "" {
		for name := range pgTriggerFate {
			if !strings.Contains(head, name) {
				t.Errorf("триггер %s не упомянут в шапке schema_pg.sql", name)
			}
		}
	}

	// rank сравнивается побайтово, как в SQLite: колонка и её уникальный индекс — COLLATE "C".
	var colColl, idxColl string
	if err := pg.QueryRow(`SELECT collation_name FROM information_schema.columns WHERE table_schema='public' AND table_name='tasks' AND column_name='rank'`).Scan(&colColl); err != nil || colColl != "C" {
		t.Errorf("tasks.rank: collation %q (%v), ждали C", colColl, err)
	}
	if err := pg.QueryRow(`SELECT co.collname FROM pg_index i
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attname = 'rank'
		JOIN pg_collation co ON co.oid = i.indcollation[0]
		WHERE i.indrelid = 'tasks'::regclass AND i.indnatts = 1 AND i.indkey[0] = a.attnum`).Scan(&idxColl); err != nil || idxColl != "C" {
		t.Errorf("индекс по tasks.rank: collation %q (%v), ждали C", idxColl, err)
	}

	pgIdx := pgIndexes(t, pg)
	pgFKs := pgForeignKeys(t, pg)

	for _, tb := range liteTables {
		if _, dropped := pgDroppedTables[tb]; dropped {
			continue
		}
		// --- колонки и типы ---
		cols := liteColumns(t, lite, tb)
		pgCols := map[string][4]string{} // имя -> тип, nullable, identity, default
		rows, err := pg.Query(`SELECT column_name, data_type, is_nullable, is_identity||':'||coalesce(identity_generation,''), coalesce(column_default,'')
			FROM information_schema.columns WHERE table_schema='public' AND table_name=$1`, tb)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var n, ty, nl, id, df string
			rows.Scan(&n, &ty, &nl, &id, &df)
			pgCols[n] = [4]string{ty, nl, id, df}
		}
		rows.Close()
		pkCols := 0
		for _, c := range cols {
			if c.pk > 0 {
				pkCols++
			}
		}
		for _, c := range cols {
			p, ok := pgCols[c.name]
			if !ok {
				t.Errorf("%s.%s: колонки нет в Postgres", tb, c.name)
				continue
			}
			if want := pgExpectedType(c.name, c.typ); p[0] != want {
				t.Errorf("%s.%s: SQLite %s -> ждали %s, в Postgres %s", tb, c.name, c.typ, want, p[0])
			}
			// NOT NULL: у INTEGER PRIMARY KEY SQLite notnull=0, в Postgres PK всегда NOT NULL.
			wantNull := !c.notnull && c.pk == 0
			if _, ok := pgNullableColumns[tb+"."+c.name]; ok {
				wantNull = true
			}
			if gotNull := p[1] == "YES"; gotNull != wantNull {
				t.Errorf("%s.%s: nullable SQLite-модель=%v, Postgres=%v", tb, c.name, wantNull, gotNull)
			}
			// DEFAULT: сверяется через таблицу соответствия выражений (pgNormDefault).
			if _, skip := pgDefaultDiffs[tb+"."+c.name]; !skip {
				got, want := pgNormDefault(p[3], p[0] == "boolean"), pgNormDefault(c.dflt, p[0] == "boolean")
				if got != want {
					t.Errorf("%s.%s: DEFAULT SQLite %q, Postgres %q", tb, c.name, c.dflt, p[3])
				}
			}
			// INTEGER PRIMARY KEY (кроме pgGivenKeys) — идентичность BY DEFAULT.
			if pkCols == 1 && c.pk == 1 && strings.EqualFold(c.typ, "INTEGER") && !pgGivenKeys[tb] {
				if p[2] != "YES:BY DEFAULT" {
					t.Errorf("%s.%s: ждали identity BY DEFAULT, в Postgres %q", tb, c.name, p[2])
				}
			}
		}
		liteNames := map[string]bool{}
		for _, c := range cols {
			liteNames[c.name] = true
		}
		for n := range pgCols {
			if !liteNames[n] && pgAddedColumns[tb+"."+n] == "" {
				t.Errorf("%s.%s: лишняя колонка в Postgres (нет в SQLite и в списке осознанных отличий)", tb, n)
			}
		}

		// --- первичный ключ ---
		sort.Slice(cols, func(i, j int) bool { return cols[i].pk < cols[j].pk })
		var litePK []string
		for _, c := range cols {
			if c.pk > 0 {
				litePK = append(litePK, c.name)
			}
		}
		if got := strings.Join(pgIdx.pk[tb], ","); got != strings.Join(litePK, ",") {
			t.Errorf("%s: первичный ключ SQLite (%s), Postgres (%s)", tb, strings.Join(litePK, ","), got)
		}

		// --- индексы ---
		irows, err := lite.Query(`SELECT name, "unique", origin, partial FROM pragma_index_list(?)`, tb)
		if err != nil {
			t.Fatal(err)
		}
		type li struct {
			name, origin    string
			unique, partial bool
		}
		var lis []li
		for irows.Next() {
			var x li
			var u, p int
			irows.Scan(&x.name, &u, &x.origin, &p)
			x.unique, x.partial = u == 1, p == 1
			lis = append(lis, x)
		}
		irows.Close()
		for _, x := range lis {
			cs := strings.Join(pgLiteStrings0(t, lite, `SELECT name FROM pragma_index_info(?) ORDER BY seqno`, x.name), ",")
			switch x.origin {
			case "c": // явный CREATE INDEX: то же имя, уникальность, колонки, частичность
				p, ok := pgIdx.named[x.name]
				if !ok {
					t.Errorf("%s: индекса %s нет в Postgres", tb, x.name)
					continue
				}
				if p.table != tb || p.cols != cs || p.unique != x.unique || p.partial != x.partial {
					t.Errorf("индекс %s: SQLite (%s: %s unique=%v partial=%v), Postgres (%s: %s unique=%v partial=%v)",
						x.name, tb, cs, x.unique, x.partial, p.table, p.cols, p.unique, p.partial)
				}
				if x.partial {
					var ddl string
					if err := lite.QueryRow(`SELECT sql FROM sqlite_master WHERE type='index' AND name=?`, x.name).Scan(&ddl); err != nil {
						t.Fatal(err)
					}
					want := pgNormPredicate(ddl[strings.Index(ddl, " WHERE ")+len(" WHERE "):])
					if got := pgNormPredicate(p.pred); got != want {
						t.Errorf("индекс %s: предикат SQLite %q, Postgres %q", x.name, want, got)
					}
				}
			case "u": // UNIQUE-ограничение: уникальный индекс на тех же колонках, имя не важно
				if !pgIdx.uniqueCols[tb+"("+cs+")"] {
					t.Errorf("%s: UNIQUE (%s) нет в Postgres", tb, cs)
				}
			}
		}

		// --- внешние ключи ---
		for _, fk := range liteForeignKeys(t, lite, tb) {
			if !pgFKs[fk] {
				if _, replaced := pgReplacedFKs[fk]; !replaced {
					t.Errorf("внешнего ключа нет в Postgres: %s", fk)
				}
			}
		}
	}
	for name := range pgIdx.named {
		if !pgContains(pgLiteStrings(t, lite, `SELECT name FROM sqlite_master WHERE type='index'`), name) && pgAddedIndexes[name] == "" {
			t.Errorf("в Postgres лишний индекс %s (нет в SQLite и в списке осознанных отличий)", name)
		}
	}
	for fk := range pgFKs {
		inLite := false
		for _, tb := range liteTables {
			for _, f := range liteForeignKeys(t, lite, tb) {
				if f == fk {
					inLite = true
				}
			}
		}
		if !inLite && pgAddedFKs[fk] == "" {
			t.Errorf("в Postgres лишний внешний ключ: %s", fk)
		}
	}
	for k := range pgReplacedFKs {
		if pgFKs[k] {
			t.Errorf("заменённый внешний ключ %q всё ещё есть", k)
		}
	}
	for k := range pgAddedFKs {
		if !pgFKs[k] {
			t.Errorf("ожидаемого нового внешнего ключа нет: %s", k)
		}
	}

	// GIN на custom: класс операторов jsonb_path_ops.
	def := pgIdx.named["tasks_custom"].def
	if !strings.Contains(def, "USING gin") || !strings.Contains(def, "custom jsonb_path_ops") {
		t.Errorf("tasks_custom: %q", def)
	}

	// Начальные данные: те же строки, что у свежей SQLite.
	for _, q := range []string{
		`SELECT name, CAST(is_default AS integer) FROM workflows ORDER BY id`,
		`SELECT workflow_id, key, label, color, category, coalesce(wip, 0), pos, CAST(waits_owner AS integer), CAST(queue AS integer) FROM workflow_statuses ORDER BY workflow_id, key`,
	} {
		if l, p := pgRowsText(t, lite, q), pgRowsText(t, pg, q); l != p {
			t.Errorf("начальные строки (%s):\nSQLite:   %s\nPostgres: %s", q, l, p)
		}
	}
	// Начальные данные: те же счётчики, что у свежей SQLite.
	for _, tb := range []string{"workflows", "workflow_statuses", "flow_rev", "projects", "labels"} {
		var ln int
		if err := lite.QueryRow(`SELECT count(*) FROM ` + tb).Scan(&ln); err != nil {
			t.Fatal(err)
		}
		if pn := pgCount(t, pg, tb); pn != ln {
			t.Errorf("начальные строки %s: SQLite %d, Postgres %d", tb, ln, pn)
		}
	}
}

// pgTry выполняет операторы в транзакции и откатывает её; отдаёт ошибку последнего оператора.
func pgTry(t *testing.T, db *sql.DB, stmts ...string) error {
	t.Helper()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i, s := range stmts {
		if _, err := tx.Exec(s); err != nil {
			if i < len(stmts)-1 {
				t.Fatalf("подготовка %q: %v", s, err)
			}
			return err
		}
	}
	return nil
}

const (
	pgSetupProjects = `INSERT INTO projects(key,name,workflow_id,created_at) VALUES ('p','P',1,now()),('q','Q',1,now())`
	pgSetupVersionQ = `INSERT INTO versions(id,project,name,created_at) VALUES (10,'q','v1',now())`
	pgSetupVersionP = `INSERT INTO versions(id,project,name,created_at) VALUES (11,'p','v1',now())`
	pgSetupTask     = `INSERT INTO tasks(id,title,project,rank,created_at,updated_at) VALUES (1,'t','p','a1',now(),now())`
	pgSetupTask2    = `INSERT INTO tasks(id,title,project,rank,created_at,updated_at) VALUES (2,'u','p','a2',now(),now())`
)

func TestPgSchemaBehavior(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)

	cases := []struct {
		name  string
		stmts []string
		code  string // SQLSTATE; пусто — успех
	}{
		// Сняты: код проверяет сам, словари — позже.
		{"снят CHECK приоритета", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,priority,created_at,updated_at) VALUES ('t','p','a1',9,now(),now())`}, ""},
		{"снят CHECK типа", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,type,created_at,updated_at) VALUES ('t','p','a1','вообще-другой',now(),now())`}, ""},
		{"снят CHECK шкалы SP", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,points,created_at,updated_at) VALUES ('t','p','a1',4,now(),now())`}, ""},
		{"снят CHECK ценности", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,value,created_at,updated_at) VALUES ('t','p','a1',99,now(),now())`}, ""},
		// Внешние ключи вместо триггеров.
		{"нет такого проекта", []string{`INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','нет','a1',now(),now())`}, "23503"},
		{"задача без проекта", []string{`INSERT INTO tasks(title,rank,created_at,updated_at) VALUES ('t','a1',now(),now())`}, ""},
		{"в проекте есть задачи", []string{pgSetupProjects, pgSetupTask, `DELETE FROM projects WHERE key='p'`}, "23503"},
		{"версия из другого проекта", []string{pgSetupProjects, pgSetupVersionQ, `INSERT INTO tasks(title,project,rank,fix_version,created_at,updated_at) VALUES ('t','p','a1',10,now(),now())`}, "23503"},
		{"версия своего проекта", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(title,project,rank,fix_version,created_at,updated_at) VALUES ('t','p','a1',11,now(),now())`}, ""},
		{"версия у задачи без проекта", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(title,rank,fix_version,created_at,updated_at) VALUES ('t','a1',11,now(),now())`}, "23514"},
		{"смена проекта при чужой версии", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(id,title,project,rank,fix_version,created_at,updated_at) VALUES (1,'t','p','a1',11,now(),now())`, `UPDATE tasks SET project='q' WHERE id=1`}, "23503"},
		// Оставшиеся CHECK и уникальные индексы.
		{"начало позже срока", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,start_date,due,created_at,updated_at) VALUES ('t','p','a1','2026-12-05','2026-12-04',now(),now())`}, "23514"},
		{"ранг на нуль", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','p','a10',now(),now())`}, "23514"},
		{"ранг с заглавной", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','p','A1',now(),now())`}, "23514"},
		{"ранг уникален", []string{pgSetupProjects, pgSetupTask, `INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','p','a1',now(),now())`}, "23505"},
		{"seq уникален в проекте", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,seq,created_at,updated_at) VALUES ('t','p','a1',1,now(),now())`, `INSERT INTO tasks(title,project,rank,seq,created_at,updated_at) VALUES ('t','p','a2',1,now(),now())`}, "23505"},
		{"пустой заголовок", []string{`INSERT INTO tasks(title,rank,created_at,updated_at) VALUES ('  ','a1',now(),now())`}, "23514"},
		{"цвет метки", []string{`INSERT INTO labels(key,name,color,created_at) VALUES ('k','k','red',now())`}, "23514"},
		{"префикс проекта", []string{`INSERT INTO projects(key,name,workflow_id,prefix,created_at) VALUES ('p','P',1,'a1',now())`}, "23514"},
		{"категория статуса", []string{`INSERT INTO workflow_statuses(workflow_id,key,label,category,pos) VALUES (1,'x','X','прочее',9)`}, "23514"},
		{"второй процесс по умолчанию", []string{`INSERT INTO workflows(name,is_default,created_at,updated_at) VALUES ('Z',true,now(),now())`}, "23505"},
		{"второй активный спринт", []string{`INSERT INTO sprints(name,state,created_at) VALUES ('a','active',now())`, `INSERT INTO sprints(name,state,created_at) VALUES ('b','active',now())`}, "23505"},
		{"минуты работы", []string{pgSetupProjects, pgSetupTask, `INSERT INTO worklogs(task_id,author,minutes,day,created_at) VALUES (1,'a',0,'2026-12-04',now())`}, "23514"},
		{"связь с собой", []string{pgSetupProjects, pgSetupTask, `INSERT INTO task_links(kind,src,dst,created_at) VALUES ('blocks',1,1,now())`}, "23514"},
		{"relates_to по возрастанию", []string{pgSetupProjects, pgSetupTask, pgSetupTask2, `INSERT INTO task_links(kind,src,dst,created_at) VALUES ('relates_to',2,1,now())`}, "23514"},
		{"один родитель", []string{pgSetupProjects, pgSetupTask, pgSetupTask2,
			`INSERT INTO tasks(id,title,project,rank,created_at,updated_at) VALUES (3,'v','p','a3',now(),now())`,
			`INSERT INTO task_links(kind,src,dst,created_at) VALUES ('parent',1,2,now())`,
			`INSERT INTO task_links(kind,src,dst,created_at) VALUES ('parent',3,2,now())`}, "23505"},
		{"каскад: комментарий уходит с задачей", []string{pgSetupProjects, pgSetupTask,
			`INSERT INTO entries(task_id,kind,author,text,at) VALUES (1,'comment','a','x',now())`, `DELETE FROM tasks WHERE id=1`}, ""},
		{"custom по умолчанию — пустой объект", []string{pgSetupProjects, pgSetupTask,
			`DO $$ BEGIN IF (SELECT custom FROM tasks WHERE id=1) <> '{}'::jsonb THEN RAISE EXCEPTION 'custom'; END IF; END $$`}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := pgTry(t, db, c.stmts...)
			var pe *pgconn.PgError
			switch {
			case c.code == "" && err != nil:
				t.Errorf("ждали успех, получили %v", err)
			case c.code != "" && !errors.As(err, &pe):
				t.Errorf("ждали SQLSTATE %s, получили %v", c.code, err)
			case c.code != "" && pe.Code != c.code:
				t.Errorf("ждали SQLSTATE %s, получили %s: %v", c.code, pe.Code, err)
			}
		})
	}

	t.Run("удаление версии обнуляет только fix_version", func(t *testing.T) {
		tx, _ := db.Begin()
		defer tx.Rollback()
		for _, s := range []string{pgSetupProjects, pgSetupVersionP,
			`INSERT INTO tasks(id,title,project,rank,fix_version,created_at,updated_at) VALUES (1,'t','p','a1',11,now(),now())`,
			`DELETE FROM versions WHERE id=11`} {
			if _, err := tx.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		var fv sql.NullInt64
		var pr sql.NullString
		if err := tx.QueryRow(`SELECT fix_version, project FROM tasks WHERE id=1`).Scan(&fv, &pr); err != nil {
			t.Fatal(err)
		}
		if fv.Valid || pr.String != "p" {
			t.Errorf("fix_version=%v project=%v: ждали NULL и 'p'", fv, pr)
		}
	})

	t.Run("GIN обслуживает custom @>", func(t *testing.T) {
		tx, _ := db.Begin()
		defer tx.Rollback()
		tx.Exec(`SET LOCAL enable_seqscan = off`)
		rows, err := tx.Query(`EXPLAIN SELECT id FROM tasks WHERE custom @> '{"cf_env":"prod"}'`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan strings.Builder
		for rows.Next() {
			var l string
			rows.Scan(&l)
			plan.WriteString(l + "\n")
		}
		if !strings.Contains(plan.String(), "tasks_custom") {
			t.Errorf("план не использует tasks_custom:\n%s", plan.String())
		}
	})

	t.Run("роль приложения: только DML", func(t *testing.T) {
		tx, _ := db.Begin()
		defer tx.Rollback()
		if _, err := tx.Exec(`SET LOCAL ROLE taskboard_app`); err != nil {
			t.Fatal(err)
		}
		// DML и последовательности работают.
		for _, s := range []string{
			`INSERT INTO sprints(name,created_at) VALUES ('s',now())`,
			`UPDATE sprints SET goal='g'`,
			`SELECT count(*) FROM task_state`,
			`DELETE FROM sprints`,
		} {
			if _, err := tx.Exec(s); err != nil {
				t.Errorf("приложению нужно: %s: %v", s, err)
			}
		}
		// DDL и чужие права — нет. Каждая попытка в точке сохранения: ошибка рвёт транзакцию.
		for _, s := range []string{
			`CREATE TABLE zz(i int)`,
			`DROP TABLE tasks`,
			`ALTER TABLE tasks ADD COLUMN zz int`,
			`TRUNCATE tasks`,
			`DROP INDEX tasks_custom`,
			`DROP VIEW task_state`,
		} {
			tx.Exec(`SAVEPOINT s`)
			_, err := tx.Exec(s)
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.Code != "42501" {
				t.Errorf("приложению нельзя: %s: получили %v", s, err)
			}
			tx.Exec(`ROLLBACK TO SAVEPOINT s`)
		}
	})
}

func pgContains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func pgLiteStrings(t *testing.T, db *sql.DB, q string, args ...any) []string {
	t.Helper()
	out := pgLiteStrings0(t, db, q, args...)
	sort.Strings(out)
	return out
}

func pgLiteStrings0(t *testing.T, db *sql.DB, q string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func liteColumns(t *testing.T, db *sql.DB, table string) []sqliteCol {
	t.Helper()
	rows, err := db.Query(`SELECT name, type, "notnull", pk, coalesce(dflt_value, '') FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []sqliteCol
	for rows.Next() {
		var c sqliteCol
		var nn int
		if err := rows.Scan(&c.name, &c.typ, &nn, &c.pk, &c.dflt); err != nil {
			t.Fatal(err)
		}
		c.notnull = nn == 1
		out = append(out, c)
	}
	return out
}

// liteForeignKeys — «таблица: колонки->родитель(колонки) действие» (действие: a r c n).
func liteForeignKeys(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT id, "table", "from", "to", on_delete FROM pragma_foreign_key_list(?) ORDER BY id, seq`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type fk struct {
		ref, act string
		from, to []string
	}
	m := map[int]*fk{}
	var order []int
	for rows.Next() {
		var id int
		var ref, from, to, act string
		rows.Scan(&id, &ref, &from, &to, &act)
		f := m[id]
		if f == nil {
			f = &fk{ref: ref, act: map[string]string{"NO ACTION": "a", "RESTRICT": "r", "CASCADE": "c", "SET NULL": "n"}[act]}
			m[id] = f
			order = append(order, id)
		}
		f.from = append(f.from, from)
		f.to = append(f.to, to)
	}
	var out []string
	for _, id := range order {
		f := m[id]
		out = append(out, table+": "+strings.Join(f.from, ",")+"->"+f.ref+"("+strings.Join(f.to, ",")+") "+f.act)
	}
	return out
}

type pgIndexInfo struct {
	table, cols, def, pred string
	unique, partial        bool
}

type pgIndexSet struct {
	named      map[string]pgIndexInfo // явные индексы (не создаваемые ограничениями)
	uniqueCols map[string]bool        // «таблица(колонки)» уникальных индексов, включая ограничения
	pk         map[string][]string
}

func pgIndexes(t *testing.T, db *sql.DB) pgIndexSet {
	t.Helper()
	rows, err := db.Query(`
		SELECT c.relname, ic.relname, i.indisunique, i.indisprimary, i.indpred IS NOT NULL,
		       EXISTS (SELECT 1 FROM pg_constraint k WHERE k.conindid = i.indexrelid),
		       pg_get_indexdef(i.indexrelid), coalesce(pg_get_expr(i.indpred, i.indrelid), ''),
		       coalesce((SELECT string_agg(a.attname, ',' ORDER BY k.ord)
		                 FROM unnest(i.indkey::int2[]) WITH ORDINALITY k(attnum, ord)
		                 JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum), '')
		FROM pg_index i
		JOIN pg_class c  ON c.oid  = i.indrelid
		JOIN pg_class ic ON ic.oid = i.indexrelid
		WHERE c.relnamespace = 'public'::regnamespace`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	set := pgIndexSet{named: map[string]pgIndexInfo{}, uniqueCols: map[string]bool{}, pk: map[string][]string{}}
	for rows.Next() {
		var tb, name, def, pred, cols string
		var uniq, primary, partial, byConstraint bool
		if err := rows.Scan(&tb, &name, &uniq, &primary, &partial, &byConstraint, &def, &pred, &cols); err != nil {
			t.Fatal(err)
		}
		if primary {
			set.pk[tb] = strings.Split(cols, ",")
			continue
		}
		if uniq && !partial {
			set.uniqueCols[tb+"("+cols+")"] = true
		}
		if !byConstraint {
			set.named[name] = pgIndexInfo{table: tb, cols: cols, def: def, pred: pred, unique: uniq, partial: partial}
		}
	}
	return set
}

func pgForeignKeys(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	agg := func(rel, keys string) string {
		return `(SELECT string_agg(a.attname, ',' ORDER BY k.ord) FROM unnest(` + keys + `) WITH ORDINALITY k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = ` + rel + ` AND a.attnum = k.attnum)`
	}
	rows, err := db.Query(`SELECT c.conrelid::regclass::text, ` + agg("c.conrelid", "c.conkey") + `,
			c.confrelid::regclass::text, ` + agg("c.confrelid", "c.confkey") + `, c.confdeltype::text
		FROM pg_constraint c WHERE c.contype = 'f' AND c.connamespace = 'public'::regnamespace`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var tb, cols, ref, refCols, act string
		if err := rows.Scan(&tb, &cols, &ref, &refCols, &act); err != nil {
			t.Fatal(err)
		}
		out[tb+": "+cols+"->"+ref+"("+refCols+") "+act] = true
	}
	return out
}

// pgNormPredicate приводит предикат частичного индекса к общему виду:
// без скобок, пробелов и приведений типа; флаг is_default = 1 ~ is_default,
// IN (…) Postgres хранит как = ANY (ARRAY[…]).
func pgNormPredicate(v string) string {
	v = strings.ReplaceAll(v, "::text", "")
	v = strings.NewReplacer("(", "", ")", "", " ", "").Replace(strings.ToLower(v))
	return strings.NewReplacer("is_default=1", "is_default", "=anyarray[", "in", "]", "").Replace(v)
}

// pgRowsText — строки запроса одним текстом (для сравнения начальных данных).
func pgRowsText(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(vals...))
	}
	return strings.Join(out, "\n")
}

func pgQueryStrings0(t *testing.T, db *sql.DB, q string, args ...any) []string {
	return pgLiteStrings0(t, db, q, args...)
}

// pgSchemaHeader — шапка schema_pg.sql (всё до первого оператора).
func pgSchemaHeader(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("schema_pg.sql")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(src), "\nDO $$")
	if i < 0 {
		t.Fatal("в schema_pg.sql нет первого DO-блока: не найти конец шапки")
	}
	return string(src[:i])
}

// pgTriggerFate — все 22 триггера SQLite v25 и то, куда каждый уехал или уедет.
var pgTriggerFate = map[string]string{
	"projects_delete":        "внешний ключ tasks.project RESTRICT (сделано в DOSKA-124)",
	"tasks_version_insert":   "составной внешний ключ (fix_version, project) (сделано в DOSKA-124)",
	"tasks_version_update":   "составной внешний ключ (fix_version, project) (сделано в DOSKA-124)",
	"tasks_start_due_ins":    "CHECK tasks_start_le_due (сделано в DOSKA-124)",
	"tasks_start_due_upd":    "CHECK tasks_start_le_due (сделано в DOSKA-124)",
	"entries_events_frozen":  "plpgsql BEFORE UPDATE (DOSKA-125; журнал только-дописывание — DOSKA-119)",
	"entry_revisions_frozen": "plpgsql BEFORE UPDATE (DOSKA-125)",
	"entry_revisions_kept":   "plpgsql BEFORE DELETE (DOSKA-125)",
	"notify_watchers":        "plpgsql AFTER INSERT или код (DOSKA-125)",
	"watch_assignee_ins":     "plpgsql или код (DOSKA-125)",
	"watch_assignee_upd":     "plpgsql или код (DOSKA-125)",
	"attachments_orphan":     "plpgsql или код (DOSKA-125)",
	"flow_rev_task_ins":      "код или statement-level plpgsql; уходит с DOSKA-122 (DOSKA-125)",
	"flow_rev_task_upd":      "то же; IS DISTINCT FROM для project (DOSKA-125)",
	"flow_rev_task_del":      "то же (DOSKA-125)",
	"flow_rev_st_ins":        "то же (DOSKA-125)",
	"flow_rev_st_upd":        "то же (DOSKA-125)",
	"flow_rev_st_del":        "то же (DOSKA-125)",
	"flow_rev_proj_upd":      "то же (DOSKA-125)",
	"flow_rev_proj_del":      "то же (DOSKA-125)",
}

// №12–13 Postgres: справочник как у SQLite №34 — вид и подпись у owner и людей, агенты из данных, псевдонимы
// владельца агентами не становятся; файл и шаг повторяются без последствий. Данные выдуманные.
func TestPgDirectoryMigration(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	pgApplyStandardStep(t, db)
	for _, f := range []string{"schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql",
		"schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql"} {
		pgApplyFile(t, db, f)
	}
	for _, q := range []string{
		`INSERT INTO users(username, name, role, created_at) VALUES ('owner', 'Owner', 'admin', now()), ('alice', 'Алиса', 'member', now())`,
		`INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES
			('a', 'a', 'project = x', 'bot-one', now(), now()), ('b', 'b', 'project = x', 'OWNER', now(), now()),
			('c', 'c', 'project = x', 'владелец', now(), now()), ('e', 'e', 'project = x', 'alice', now(), now())`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ctx := context.Background()
	for range 2 {
		pgApplyFile(t, db, "schema_pg_010_directory.sql")
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = conn.Raw(func(dc any) error {
			tx, err := dc.(*stdlib.Conn).Conn().Begin(ctx)
			if err != nil {
				return err
			}
			if err := seedAgentsPG(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
			return tx.Commit(ctx)
		})
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	got := pgQueryStrings(t, db, `SELECT author || ':' || kind || ':' || username FROM users ORDER BY author`)
	want := []string{"alice:human:alice", "bot-one:agent:" + AgentUsername("bot-one"), "владелец:owner:owner"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("справочник: %v, ждали %v", got, want)
	}
}

// №14 + шаг project-roles: посев ролей и схемы по умолчанию и перенос сегодняшних прав; повторный накат ничего
// не меняет и не возвращает снятых участников. Данные выдуманные.
func TestPgRolesMigration(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	pgApplyStandardStep(t, db)
	for _, f := range []string{"schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql",
		"schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql", "schema_pg_010_directory.sql"} {
		pgApplyFile(t, db, f)
	}
	for _, q := range []string{
		`INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('alfa', 'Alfa', 1, now()), ('bravo', 'Bravo', 1, now())`,
		`INSERT INTO users(id, username, name, role, kind, author, created_at) VALUES
			(1, 'owner', 'Owner', 'admin', 'owner', 'владелец', now()), (2, 'eve', 'Eve', 'member', 'human', 'eve', now()),
			(3, '~bot', 'bot-kilo', 'member', 'agent', 'bot-kilo', now())`,
		`INSERT INTO project_members(project, user_id, role) VALUES ('alfa', 2, 'editor'), ('bravo', 2, 'viewer')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ctx := context.Background()
	apply := func() {
		pgApplyFile(t, db, "schema_pg_011_roles.sql")
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		err = conn.Raw(func(dc any) error {
			tx, err := dc.(*stdlib.Conn).Conn().Begin(ctx)
			if err != nil {
				return err
			}
			if err := seedRolesPG(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
			return tx.Commit(ctx)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	apply()
	members := `SELECT project || ':' || subject || ':' || role FROM project_role_members ORDER BY 1`
	got := pgQueryStrings(t, db, members)
	want := []string{"alfa:1:administrator", "alfa:2:developer", "alfa:3:developer", "bravo:1:administrator", "bravo:2:viewer", "bravo:3:developer"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("участники после посева: %v, ждали %v", got, want)
	}
	grants := pgQueryStrings(t, db, `SELECT role || ':' || string_agg(permission, ',' ORDER BY permission) FROM scheme_grants GROUP BY role ORDER BY role`)
	if strings.Join(grants, " ") != "administrator:administer,browse,comment,create,delete,edit,manage_sprints,transition "+
		"developer:browse,comment,create,edit,transition viewer:browse" {
		t.Fatalf("выдача схемы по умолчанию: %v", grants)
	}
	if n := pgQueryStrings(t, db, `SELECT key FROM projects WHERE permission_scheme IS NULL`); len(n) != 0 {
		t.Fatalf("проекты без схемы: %v", n)
	}
	if _, err := db.Exec(`DELETE FROM project_role_members WHERE subject = '2'`); err != nil {
		t.Fatal(err)
	}
	apply()
	if got := pgQueryStrings(t, db, members); len(got) != 4 {
		t.Fatalf("повторный накат вернул участников: %v", got)
	}
}
