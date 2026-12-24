package store

// Разовый перенос данных SQLite → Postgres и сверка (doska -import-sqlite, -verify-sqlite).
// Источник открывается только на чтение. Схему цели перенос не меняет: список таблиц и колонок
// берётся из каталога Postgres и обязан совпасть с SQLite по именам — расхождение это отказ
// до первой записи. Запись идёт одной транзакцией вместе со сверкой: расхождение или сбой
// оставляют цель прежней.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/menkar-dev/doska/internal/issue"
)

type ImportOptions struct {
	// DryRun — перенос и сверка выполняются целиком, транзакция откатывается.
	DryRun bool
	// Replace — в цели уже есть данные доски: стереть их и записать данные источника.
	Replace bool
	// AppRole — роль, под которой к цели ходит доска; пусто — taskboard_app.
	AppRole string
}

type TableReport struct {
	Table                string
	Source, Target       int
	SourceSum, TargetSum string
	// Diffs — первые расхождения по ключам строк.
	Diffs []string
}

func (t TableReport) OK() bool {
	return t.Source == t.Target && t.SourceSum == t.TargetSum && len(t.Diffs) == 0
}

type CheckReport struct {
	Name   string
	OK     bool
	Detail string
}

type ImportReport struct {
	Tables []TableReport
	Checks []CheckReport
	// Committed — данные записаны в цель (не пробный прогон и сверка сошлась).
	Committed bool
}

func (r *ImportReport) OK() bool {
	for _, t := range r.Tables {
		if !t.OK() {
			return false
		}
	}
	for _, c := range r.Checks {
		if !c.OK {
			return false
		}
	}
	return true
}

func (r *ImportReport) Print(w io.Writer) {
	rows := 0
	fmt.Fprintf(w, "%-22s %9s %9s  %-12s %-12s\n", "таблица", "SQLite", "Postgres", "сумма SQLite", "сумма Postgres")
	for _, t := range r.Tables {
		mark := "ok"
		if !t.OK() {
			mark = "РАСХОЖДЕНИЕ"
		}
		fmt.Fprintf(w, "%-22s %9d %9d  %-12s %-12s %s\n", t.Table, t.Source, t.Target, t.SourceSum, t.TargetSum, mark)
		for _, d := range t.Diffs {
			fmt.Fprintf(w, "    %s\n", d)
		}
		rows += t.Source
	}
	fmt.Fprintf(w, "таблиц %d, строк в источнике %d\n", len(r.Tables), rows)
	for _, c := range r.Checks {
		mark := "ok"
		if !c.OK {
			mark = "РАСХОЖДЕНИЕ"
		}
		fmt.Fprintf(w, "сверка «%s»: %s %s\n", c.Name, c.Detail, mark)
	}
}

// ErrImportMismatch — сверка после переноса не сошлась; подробности — в отчёте.
var ErrImportMismatch = errors.New("the copy in Postgres differs from the SQLite source")

// xferSkipTables — таблицы цели, которых нет в источнике и которые перенос не трогает.
var xferSkipTables = map[string]bool{"schema_version": true}

// xferSeeded — таблицы, которые заполняют сами миграции (audit — их же записью о посеве процесса):
// строки в них не значат, что цель в работе.
var xferSeeded = map[string]bool{"workflows": true, "workflow_statuses": true, "workflow_transitions": true,
	"fields": true, "flow_rev": true, "audit": true,
	"roles": true, "permission_schemes": true, "scheme_grants": true, "demo_state": true, "launch_home": true}

const xferMaxDiffs = 5

type xferCol struct {
	name, typ string
}

type xferTable struct {
	name     string
	cols     []xferCol
	pk       []int  // индексы колонок ключа; пусто — ключ вся строка
	identity string // колонка с последовательностью
}

type xferRow = []*string

// ImportSQLite переносит все данные файла SQLite в Postgres по url (владелец схемы) и сверяет
// результат с источником. Отчёт возвращается и при расхождении (вместе с ErrImportMismatch).
func ImportSQLite(ctx context.Context, path, url string, opt ImportOptions) (*ImportReport, error) {
	return transfer(ctx, path, url, opt, false)
}

// VerifySQLite сверяет Postgres с файлом SQLite, ничего не записывая. Имеет смысл, пока доска
// не начала писать в Postgres: после этого базы расходятся по делу.
func VerifySQLite(ctx context.Context, path, url string) (*ImportReport, error) {
	return transfer(ctx, path, url, ImportOptions{}, true)
}

func transfer(ctx context.Context, path, url string, opt ImportOptions, verifyOnly bool) (*ImportReport, error) {
	sidecars := liteSidecars(path)
	// Свои -wal/-shm убираются только после настоящего переноса: он идёт при остановленной доске, а
	// пробный прогон и сверка — нет, и стартующая доска могла бы открыть эти файлы.
	sidecars.owned = sidecars.owned && !verifyOnly && !opt.DryRun
	lite, err := openLiteSource(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		lite.Close()
		sidecars.cleanup()
	}()
	// Одна читающая транзакция — один снимок источника на все таблицы и сверки.
	ltx, err := lite.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer ltx.Rollback()

	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errors.New("the Postgres URL cannot be parsed") // сама ошибка могла бы напечатать пароль
	}
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	cfg.RuntimeParams["datestyle"] = "ISO"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("the database does not respond: %w", err)
	}
	defer conn.Close(context.Background())

	if err := checkVersions(ctx, ltx, conn); err != nil {
		return nil, err
	}
	plan, err := xferPlan(ctx, ltx, conn)
	if err != nil {
		return nil, err
	}
	src, err := readSource(ctx, ltx, plan)
	if err != nil {
		return nil, err
	}

	level := pgx.ReadCommitted
	if verifyOnly {
		level = pgx.RepeatableRead
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: level})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())

	if !verifyOnly {
		if err := writeTarget(ctx, ltx, tx, plan, src, opt); err != nil {
			return nil, err
		}
	}
	rep, err := compare(ctx, ltx, tx, plan, src)
	if err != nil {
		return nil, err
	}
	if !rep.OK() {
		return rep, ErrImportMismatch
	}
	if verifyOnly || opt.DryRun {
		return rep, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	rep.Committed = true
	// Статистика планировщика после массовой вставки; неудача переносу не мешает.
	conn.Exec(ctx, `ANALYZE`)
	return rep, nil
}

// openLiteSource открывает файл SQLite только на чтение. Без immutable: оставшийся журнал WAL
// (доску остановили не чисто) должен быть прочитан, а не пропущен.
func openLiteSource(ctx context.Context, path string) (*sql.DB, error) {
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return nil, fmt.Errorf("SQLite file %s cannot be read", path)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil {
		db.Close()
		return nil, fmt.Errorf("SQLite file %s: %w", path, err)
	}
	if res != "ok" {
		db.Close()
		return nil, fmt.Errorf("SQLite file %s fails integrity_check: %s", path, res)
	}
	return db, nil
}

// liteSide — файлы -wal и -shm рядом с источником: читающее соединение создаёт их у базы в режиме
// WAL и убрать за собой не может. Убираются только свои (до открытия их не было) и только пустые.
type liteSide struct {
	path  string
	owned bool
}

func liteSidecars(path string) liteSide {
	_, errWal := os.Stat(path + "-wal")
	_, errShm := os.Stat(path + "-shm")
	return liteSide{path, os.IsNotExist(errWal) && os.IsNotExist(errShm)}
}

func (l liteSide) cleanup() {
	if !l.owned {
		return
	}
	if fi, err := os.Stat(l.path + "-wal"); err == nil && fi.Size() != 0 {
		return
	}
	os.Remove(l.path + "-wal")
	os.Remove(l.path + "-shm")
}

func checkVersions(ctx context.Context, ltx *sql.Tx, conn *pgx.Conn) error {
	var v int
	if err := ltx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v != len(migrations) {
		return fmt.Errorf("the SQLite schema is at version %d, this binary needs %d: start this version of doska on "+
			"the SQLite file once (it migrates it), then repeat", v, len(migrations))
	}
	var have bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('public.schema_version') IS NOT NULL`).Scan(&have); err != nil {
		return err
	}
	cur := 0
	if have {
		if err := conn.QueryRow(ctx, `SELECT COALESCE(max(version), 0) FROM schema_version`).Scan(&cur); err != nil {
			return err
		}
	}
	if cur != len(PgMigrations) {
		return fmt.Errorf("the Postgres schema is at version %d, this binary needs %d: run doska -migrate first", cur, len(PgMigrations))
	}
	return nil
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// xferPlan строит порядок и состав переноса из каталога Postgres и сверяет его с SQLite.
func xferPlan(ctx context.Context, ltx *sql.Tx, conn *pgx.Conn) ([]*xferTable, error) {
	rows, err := conn.Query(ctx, `SELECT c.table_name, c.column_name, c.data_type, c.is_identity = 'YES', c.is_generated <> 'NEVER'
		FROM information_schema.columns c JOIN information_schema.tables t
			ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		ORDER BY c.table_name, c.ordinal_position`)
	if err != nil {
		return nil, err
	}
	byName := map[string]*xferTable{}
	var names []string
	var problems []string
	for rows.Next() {
		var tb, col, typ string
		var identity, generated bool
		if err := rows.Scan(&tb, &col, &typ, &identity, &generated); err != nil {
			rows.Close()
			return nil, err
		}
		if xferSkipTables[tb] || generated {
			continue
		}
		t := byName[tb]
		if t == nil {
			t = &xferTable{name: tb}
			byName[tb] = t
			names = append(names, tb)
		}
		if !xferTypes[typ] {
			problems = append(problems, fmt.Sprintf("%s.%s: тип Postgres %q переносу не известен", tb, col, typ))
		}
		if identity {
			t.identity = col
		}
		t.cols = append(t.cols, xferCol{col, typ})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	pk, err := conn.Query(ctx, `SELECT r.relname, a.attname FROM pg_constraint c
		JOIN pg_class r ON r.oid = c.conrelid
		JOIN unnest(c.conkey) WITH ORDINALITY k(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
		WHERE c.contype = 'p' AND c.connamespace = 'public'::regnamespace ORDER BY r.relname, k.ord`)
	if err != nil {
		return nil, err
	}
	for pk.Next() {
		var tb, col string
		if err := pk.Scan(&tb, &col); err != nil {
			pk.Close()
			return nil, err
		}
		if t := byName[tb]; t != nil {
			for i, c := range t.cols {
				if c.name == col {
					t.pk = append(t.pk, i)
				}
			}
		}
	}
	pk.Close()
	if err := pk.Err(); err != nil {
		return nil, err
	}

	liteTables, err := StringList(ctx, ltx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	for _, tb := range liteTables {
		if byName[tb] == nil {
			problems = append(problems, fmt.Sprintf("таблица %s есть в SQLite, но не в Postgres", tb))
		}
	}
	for _, tb := range names {
		liteCols, err := StringList(ctx, ltx, `SELECT name FROM pragma_table_info(?)`, tb)
		if err != nil {
			return nil, err
		}
		if len(liteCols) == 0 {
			problems = append(problems, fmt.Sprintf("таблица %s есть в Postgres, но не в SQLite", tb))
			continue
		}
		have := map[string]bool{}
		for _, c := range liteCols {
			have[c] = true
		}
		for _, c := range byName[tb].cols {
			if !have[c.name] {
				problems = append(problems, fmt.Sprintf("колонка %s.%s есть в Postgres, но не в SQLite", tb, c.name))
			}
			delete(have, c.name)
		}
		for c := range have {
			problems = append(problems, fmt.Sprintf("колонка %s.%s есть в SQLite, но не в Postgres", tb, c))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("the SQLite and Postgres schemas do not match, nothing was written:\n  %s", strings.Join(problems, "\n  "))
	}

	fk, err := conn.Query(ctx, `SELECT r.relname, f.relname FROM pg_constraint c
		JOIN pg_class r ON r.oid = c.conrelid JOIN pg_class f ON f.oid = c.confrelid
		WHERE c.contype = 'f' AND c.connamespace = 'public'::regnamespace`)
	if err != nil {
		return nil, err
	}
	deps := map[string][]string{}
	for fk.Next() {
		var child, parent string
		if err := fk.Scan(&child, &parent); err != nil {
			fk.Close()
			return nil, err
		}
		deps[child] = append(deps[child], parent)
	}
	fk.Close()
	if err := fk.Err(); err != nil {
		return nil, err
	}
	order, err := parentsFirst(names, deps)
	if err != nil {
		return nil, err
	}
	plan := make([]*xferTable, len(order))
	for i, n := range order {
		plan[i] = byName[n]
	}
	return plan, nil
}

// parentsFirst упорядочивает таблицы так, чтобы цель внешнего ключа шла раньше ссылающейся:
// ключи при вставке остаются включёнными и проверяют перенос.
func parentsFirst(names []string, deps map[string][]string) ([]string, error) {
	sort.Strings(names)
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
	}
	done := map[string]bool{}
	var out []string
	for len(out) < len(names) {
		progress := false
		for _, n := range names {
			if done[n] {
				continue
			}
			ready := true
			for _, p := range deps[n] {
				if p != n && known[p] && !done[p] {
					ready = false
					break
				}
			}
			if ready {
				done[n] = true
				out = append(out, n)
				progress = true
			}
		}
		if !progress {
			return nil, errors.New("foreign keys between tables form a cycle: the transfer cannot order them")
		}
	}
	return out, nil
}

// readSource читает и проверяет все строки источника; ошибки значений собираются по всем
// таблицам, чтобы пробный прогон показал их разом.
func readSource(ctx context.Context, ltx *sql.Tx, plan []*xferTable) (map[string][]xferRow, error) {
	out := map[string][]xferRow{}
	var bad []string
	nbad := 0
	for _, t := range plan {
		cols := make([]string, len(t.cols))
		for i, c := range t.cols {
			cols[i] = quoteIdent(c.name)
		}
		// #nosec G202 -- имена таблиц и колонок из каталога Postgres, в кавычках quoteIdent; значений клиента нет
		rows, err := ltx.QueryContext(ctx, `SELECT `+strings.Join(cols, ", ")+` FROM `+quoteIdent(t.name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.name, err)
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		var list []xferRow
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return nil, fmt.Errorf("%s: %w", t.name, err)
			}
			row := make(xferRow, len(cols))
			for i, c := range t.cols {
				v, err := liteValue(c.typ, vals[i])
				if err != nil {
					nbad++
					if len(bad) < 30 {
						var key []string
						for _, k := range t.pk {
							key = append(key, fmt.Sprintf("%s=%v", t.cols[k].name, vals[k]))
						}
						bad = append(bad, fmt.Sprintf("%s.%s (%s): %v", t.name, c.name, strings.Join(key, ", "), err))
					}
					continue
				}
				row[i] = v
			}
			list = append(list, row)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", t.name, err)
		}
		out[t.name] = list
	}
	if nbad > 0 {
		return nil, fmt.Errorf("the SQLite source has %d value(s) Postgres would not accept, nothing was written:\n  %s",
			nbad, strings.Join(bad, "\n  "))
	}
	return out, nil
}

func writeTarget(ctx context.Context, ltx *sql.Tx, tx pgx.Tx, plan []*xferTable, src map[string][]xferRow, opt ImportOptions) error {
	// Работающая на этой базе доска встала бы на TRUNCATE и увидела бы подмену данных под собой.
	role := opt.AppRole
	if role == "" {
		role = "taskboard_app"
	}
	var busy int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = $1 AND pid <> pg_backend_pid()`, role).Scan(&busy); err != nil {
		return err
	}
	if busy > 0 {
		return fmt.Errorf("the board is connected to this Postgres database (role %s): stop it first", role)
	}
	if !opt.Replace {
		var held []string
		for _, t := range plan {
			if xferSeeded[t.name] {
				continue
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+quoteIdent(t.name)).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				held = append(held, fmt.Sprintf("%s: %d", t.name, n))
			}
		}
		changed, err := changedRoleSeed(ctx, tx)
		if err != nil {
			return err
		}
		for _, name := range changed {
			held = append(held, name+": changed")
		}
		if len(held) > 0 {
			sort.Strings(held)
			return fmt.Errorf("the Postgres database already holds board data (%s): nothing was written; "+
				"-import-replace erases it and writes the SQLite data", strings.Join(held, ", "))
		}
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, pgLockWrite); err != nil {
		return err
	}
	quoted := make([]string, len(plan))
	for i, t := range plan {
		quoted[i] = quoteIdent(t.name)
		// Триггеры доски (наблюдатели, уведомления, счётчик правок) дописали бы строки поверх
		// переносимых; внешние ключи при этом остаются включёнными.
		if _, err := tx.Exec(ctx, `ALTER TABLE `+quoted[i]+` DISABLE TRIGGER USER`); err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	// RESTART IDENTITY в той же транзакции: откат возвращает и последовательности.
	if _, err := tx.Exec(ctx, `TRUNCATE `+strings.Join(quoted, ", ")+` RESTART IDENTITY`); err != nil {
		return err
	}
	for _, t := range plan {
		if err := insertRows(ctx, tx, t, src[t.name]); err != nil {
			return err
		}
	}
	for i, t := range plan {
		if t.identity != "" {
			if err := setSequence(ctx, ltx, tx, t); err != nil {
				return fmt.Errorf("%s: %w", t.name, err)
			}
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE `+quoted[i]+` ENABLE TRIGGER USER`); err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	return nil
}

// changedRoleSeed называет таблицы прав цели, которые уже отличаются от посева seedRoles: настроенные
// администратором роли перенос без -import-replace не стирает.
func changedRoleSeed(ctx context.Context, tx pgx.Tx) ([]string, error) {
	var grants []string
	for role, perms := range seedRoleGrants {
		for _, p := range perms {
			grants = append(grants, "Default/"+p+"/"+role)
		}
	}
	var out []string
	for _, c := range []struct {
		table, query string
		want         []string
	}{
		{"roles", `SELECT key || '/' || name FROM roles`, []string{issue.RoleKeyAdministrator + "/Administrator",
			issue.RoleKeyDeveloper + "/Developer", issue.RoleKeyViewer + "/Viewer"}},
		{"permission_schemes", `SELECT name || '/' || is_default::text FROM permission_schemes`, []string{"Default/true"}},
		{"scheme_grants", `SELECT s.name || '/' || g.permission || '/' || g.role
			FROM scheme_grants g JOIN permission_schemes s ON s.id = g.scheme_id`, grants},
	} {
		rows, err := tx.Query(ctx, c.query)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.table, err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.table, err)
		}
		sort.Strings(got)
		sort.Strings(c.want)
		if !slices.Equal(got, c.want) {
			out = append(out, c.table)
		}
	}
	return out, nil
}

func insertRows(ctx context.Context, tx pgx.Tx, t *xferTable, rows []xferRow) error {
	cols := make([]string, len(t.cols))
	vals := make([]string, len(t.cols))
	for i, c := range t.cols {
		cols[i] = quoteIdent(c.name)
		// Значение уходит текстом, разбирает его сам Postgres — тем же приведением, что и запись доски.
		vals[i] = fmt.Sprintf("$%d::text::%s", i+1, c.typ)
	}
	q := `INSERT INTO ` + quoteIdent(t.name) + ` (` + strings.Join(cols, ", ") + `) VALUES (` + strings.Join(vals, ", ") + `)`
	const chunk = 500
	for start := 0; start < len(rows); start += chunk {
		end := min(start+chunk, len(rows))
		b := &pgx.Batch{}
		for _, r := range rows[start:end] {
			args := make([]any, len(r))
			for i, v := range r {
				if v != nil {
					args[i] = *v
				}
			}
			b.Queue(q, args...)
		}
		br := tx.SendBatch(ctx, b)
		for i := start; i < end; i++ {
			if _, err := br.Exec(); err != nil {
				br.Close()
				return fmt.Errorf("%s, row %s: %s", t.name, rowLabel(t, rows[i]), pgErrText(err))
			}
		}
		if err := br.Close(); err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	return nil
}

func pgErrText(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		s := pe.Message
		if pe.ConstraintName != "" {
			s += " (constraint " + pe.ConstraintName + ")"
		}
		if pe.ColumnName != "" {
			s += " (column " + pe.ColumnName + ")"
		}
		return s + " [" + pe.Code + "]"
	}
	return err.Error()
}

// setSequence ставит последовательность на наибольший выданный номер: наибольший id в таблице
// или счётчик AUTOINCREMENT источника, если он дальше. Пустая таблица остаётся с начальным значением.
func setSequence(ctx context.Context, ltx *sql.Tx, tx pgx.Tx, t *xferTable) error {
	var last int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(`+quoteIdent(t.identity)+`), 0) FROM `+quoteIdent(t.name)).Scan(&last); err != nil {
		return err
	}
	var auto bool
	if err := ltx.QueryRowContext(ctx, `SELECT count(*) > 0 FROM sqlite_master WHERE name = 'sqlite_sequence'`).Scan(&auto); err != nil {
		return err
	}
	if auto {
		var seq sql.NullInt64
		err := ltx.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = ?`, t.name).Scan(&seq)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if seq.Int64 > last {
			last = seq.Int64
		}
	}
	if last == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence($1, $2), $3, true)`, quoteIdent(t.name), t.identity, last)
	return err
}

// compare читает цель обратно и сверяет с источником: число строк, сумма по содержимому каждой
// таблицы, сводные запросы через представления доски и последовательности.
func compare(ctx context.Context, ltx *sql.Tx, tx pgx.Tx, plan []*xferTable, src map[string][]xferRow) (*ImportReport, error) {
	rep := &ImportReport{}
	for _, t := range plan {
		want := map[string]string{}
		for _, r := range src[t.name] {
			k, d, err := rowDigest(t, r)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", t.name, err)
			}
			want[k] = d
		}
		exprs := make([]string, len(t.cols))
		for i, c := range t.cols {
			exprs[i] = pgTextExpr(c.typ, quoteIdent(c.name))
		}
		rows, err := tx.Query(ctx, `SELECT `+strings.Join(exprs, ", ")+` FROM `+quoteIdent(t.name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.name, err)
		}
		got := map[string]string{}
		n := 0
		for rows.Next() {
			r := make(xferRow, len(t.cols))
			ptrs := make([]any, len(r))
			for i := range r {
				ptrs[i] = &r[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return nil, fmt.Errorf("%s: %w", t.name, err)
			}
			k, d, err := rowDigest(t, r)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("%s: %w", t.name, err)
			}
			got[k] = d
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", t.name, err)
		}
		tr := TableReport{Table: t.name, Source: len(src[t.name]), Target: n, SourceSum: tableSum(want), TargetSum: tableSum(got)}
		// Строки с одинаковым ключом в одной из баз схлопнулись бы в карте: число строк сверяется отдельно.
		if len(want) != tr.Source || len(got) != tr.Target {
			tr.Diffs = append(tr.Diffs, "повторяющиеся ключи строк")
		}
		tr.Diffs = append(tr.Diffs, diffKeys(want, got)...)
		rep.Tables = append(rep.Tables, tr)
	}
	sort.Slice(rep.Tables, func(i, j int) bool { return rep.Tables[i].Table < rep.Tables[j].Table })

	for _, c := range xferChecks {
		a, err := liteLines(ctx, ltx, c.query)
		if err != nil {
			return nil, fmt.Errorf("check %q on SQLite: %w", c.name, err)
		}
		b, err := pgLines(ctx, tx, c.query)
		if err != nil {
			return nil, fmt.Errorf("check %q on Postgres: %w", c.name, err)
		}
		cr := CheckReport{Name: c.name, OK: strings.Join(a, "\n") == strings.Join(b, "\n"),
			Detail: fmt.Sprintf("строк %d / %d", len(a), len(b))}
		if !cr.OK {
			cr.Detail += "; первое расхождение: " + firstDiff(a, b)
		}
		rep.Checks = append(rep.Checks, cr)
	}

	seq := CheckReport{Name: "последовательности впереди номеров", OK: true}
	checked := 0
	for _, t := range plan {
		if t.identity == "" {
			continue
		}
		var name *string
		if err := tx.QueryRow(ctx, `SELECT pg_get_serial_sequence($1, $2)`, quoteIdent(t.name), t.identity).Scan(&name); err != nil {
			return nil, err
		}
		if name == nil {
			continue
		}
		var next, last int64
		// *name — имя из каталога, уже в кавычках, если они нужны.
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN is_called THEN last_value + 1 ELSE last_value END FROM `+*name).Scan(&next); err != nil {
			return nil, err
		}
		if err := tx.QueryRow(ctx, `SELECT COALESCE(max(`+quoteIdent(t.identity)+`), 0) FROM `+quoteIdent(t.name)).Scan(&last); err != nil {
			return nil, err
		}
		checked++
		if next <= last {
			seq.OK = false
			seq.Detail += fmt.Sprintf("%s: следующий номер %d, а в таблице уже %d; ", t.name, next, last)
		}
	}
	seq.Detail += "таблиц " + strconv.Itoa(checked)
	rep.Checks = append(rep.Checks, seq)
	return rep, nil
}

// xferChecks — сводные запросы на общем подмножестве SQL: считают то, что видит доска (через её
// представления), независимо от построчной сверки.
var xferChecks = []struct{ name, query string }{
	{"задачи в task_state по проектам и статусам", `SELECT t.project, s.status_key, count(*), CAST(COALESCE(sum(t.points), 0) AS integer)
		FROM tasks t JOIN task_state s ON s.task_id = t.id GROUP BY t.project, s.status_key`},
	{"задачи и SP по спринтам", `SELECT sprint_id, category, count(*), CAST(COALESCE(sum(points), 0) AS integer)
		FROM sprint_members GROUP BY sprint_id, category`},
	{"записи журнала по задачам", `SELECT task_id, kind, count(*) FROM entries GROUP BY task_id, kind`},
	{"связи по видам", `SELECT kind, count(*) FROM task_links GROUP BY kind`},
}

func liteLines(ctx context.Context, ltx *sql.Tx, q string) ([]string, error) {
	rows, err := ltx.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		out = append(out, lineOf(vals))
	}
	sort.Strings(out)
	return out, rows.Err()
}

func pgLines(ctx context.Context, tx pgx.Tx, q string) ([]string, error) {
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		out = append(out, lineOf(vals))
	}
	sort.Strings(out)
	return out, rows.Err()
}

func lineOf(vals []any) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		parts[i] = fmt.Sprint(v)
	}
	return strings.Join(parts, " | ")
}

func firstDiff(a, b []string) string {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y string
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return fmt.Sprintf("SQLite «%s», Postgres «%s»", x, y)
		}
	}
	return ""
}

// rowDigest — ключ строки (значения первичного ключа) и сумма её содержимого.
func rowDigest(t *xferTable, r xferRow) (key, digest string, err error) {
	h := sha256.New()
	norm := make([]string, len(r))
	for i, v := range r {
		if v == nil {
			h.Write([]byte{0})
			norm[i] = "\x00"
			continue
		}
		s, err := normalize(t.cols[i].typ, *v)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", t.cols[i].name, err)
		}
		norm[i] = s
		fmt.Fprintf(h, "\x01%d:", len(s))
		io.WriteString(h, s)
	}
	idx := t.pk
	if len(idx) == 0 {
		idx = make([]int, len(r))
		for i := range idx {
			idx[i] = i
		}
	}
	parts := make([]string, len(idx))
	for i, c := range idx {
		parts[i] = norm[c]
	}
	return strings.Join(parts, "\x1f"), hex.EncodeToString(h.Sum(nil)), nil
}

func rowLabel(t *xferTable, r xferRow) string {
	var parts []string
	for _, c := range t.pk {
		v := "NULL"
		if r[c] != nil {
			v = *r[c]
		}
		parts = append(parts, t.cols[c].name+"="+v)
	}
	if len(parts) == 0 {
		return "(no key)"
	}
	return strings.Join(parts, ", ")
}

// tableSum — сумма таблицы, не зависящая от порядка строк: у баз разный порядок текста.
func tableSum(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%d:%s=%s\n", len(k), k, m[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func diffKeys(want, got map[string]string) []string {
	var miss, extra, differ []string
	for k, d := range want {
		g, ok := got[k]
		switch {
		case !ok:
			miss = append(miss, k)
		case g != d:
			differ = append(differ, k)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			extra = append(extra, k)
		}
	}
	var out []string
	for _, g := range []struct {
		what string
		keys []string
	}{{"нет в Postgres", miss}, {"отличается", differ}, {"лишняя в Postgres", extra}} {
		if len(g.keys) == 0 {
			continue
		}
		sort.Strings(g.keys)
		shown := g.keys[:min(len(g.keys), xferMaxDiffs)]
		for i, k := range shown {
			shown[i] = strings.ReplaceAll(k, "\x1f", ",")
		}
		out = append(out, fmt.Sprintf("%s: %d (ключи: %s)", g.what, len(g.keys), strings.Join(shown, "; ")))
	}
	return out
}
