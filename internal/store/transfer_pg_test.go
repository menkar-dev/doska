//go:build pg && !ui

package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// xferSource — файл SQLite с проектом, задачей и комментарием; tweak правит его в обход доски.
func xferSource(t *testing.T, tweak ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "board.db")
	s, err := OpenStore(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		s.Close()
		t.Fatal(err)
	}
	// Агент с выданным именем: перенос несёт и профиль.
	if _, err := s.EnsureAgent(ctx, "bot-kilo"); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_profiles(user_id, role, leased_until, lease_card)
		SELECT id, 'dev', '2026-05-01T12:00:00.000Z', 'INF-1' FROM users WHERE author = 'bot-kilo'`); err != nil {
		s.Close()
		t.Fatal(err)
	}
	id := Mk(t, s, "задача", WithPoints(3))
	if _, err := s.Comment(ctx, id, "claude-a", "комментарий @claude-b"); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO task_imports(task_id, project, source, orig_key, imported_at, hashes)
		VALUES (?, 'infra', 'csv', 'OLD-1', '2026-05-01T12:00:00.000Z', '{}')`, id); err != nil {
		s.Close()
		t.Fatal(err)
	}
	s.Close()
	if len(tweak) > 0 {
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(0)&_pragma=ignore_check_constraints(1)")
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range tweak {
			if _, err := db.Exec(q); err != nil {
				db.Close()
				t.Fatalf("%s: %v", q, err)
			}
		}
		db.Close()
	}
	return path
}

// xferTarget — свежая база Postgres с накатанной схемой; отдаёт её адрес и соединение владельца.
func xferTarget(t *testing.T) (string, *sql.DB) {
	t.Helper()
	raw := PgAdminURL(t)
	tpl, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	name := PgRandName("tb_e_")
	if _, err := admin.Exec(`CREATE DATABASE ` + name + ` TEMPLATE ` + tpl); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", PgDBURL(raw, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`)
	})
	return PgDBURL(raw, name), db
}

// xferState — отпечаток цели: строки всех таблиц, последовательности и состояние триггеров.
func xferState(t *testing.T, db *sql.DB) string {
	t.Helper()
	var parts []string
	for _, tb := range pgQueryStrings(t, db, `SELECT tablename::text FROM pg_tables WHERE schemaname = 'public'`) {
		parts = append(parts, pgQueryStrings(t, db, `SELECT '`+tb+`:' || x::text FROM `+tb+` x`)...)
	}
	for _, seq := range pgQueryStrings(t, db, `SELECT sequencename::text FROM pg_sequences WHERE schemaname = 'public'`) {
		parts = append(parts, pgQueryStrings(t, db, `SELECT '`+seq+`=' || last_value || ',' || is_called FROM `+seq)...)
	}
	parts = append(parts, pgQueryStrings(t, db, `SELECT tgname || ':' || tgenabled::text FROM pg_trigger WHERE NOT tgisinternal`)...)
	return strings.Join(parts, "\n")
}

func fileSum(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Пробный прогон ничего не оставляет в цели — ни строк, ни сдвинутых последовательностей, ни
// выключенных триггеров; источник не меняется ни им, ни настоящим переносом.
func TestImportDryRunAndSourceUntouched(t *testing.T) {
	ctx := context.Background()
	path := xferSource(t)
	url, db := xferTarget(t)
	srcBefore, before := fileSum(t, path), xferState(t, db)

	rep, err := ImportSQLite(ctx, path, url, ImportOptions{DryRun: true})
	if err != nil || rep.Committed || !rep.OK() {
		t.Fatalf("пробный прогон: %v", err)
	}
	if got := xferState(t, db); got != before {
		t.Fatalf("пробный прогон изменил цель:\nбыло\n%s\nстало\n%s", before, got)
	}
	rep, err = ImportSQLite(ctx, path, url, ImportOptions{})
	if err != nil || !rep.Committed {
		t.Fatalf("перенос: %v", err)
	}
	if fileSum(t, path) != srcBefore {
		t.Fatal("перенос изменил файл SQLite")
	}
	// Свои -wal/-shm убирает только настоящий перенос; оставленные пробным прогоном он уже не считает своими.
	clean := xferSource(t)
	if rep, err := ImportSQLite(ctx, clean, url, ImportOptions{Replace: true}); err != nil || !rep.Committed {
		t.Fatalf("перенос чистого файла: %v", err)
	}
	if left, _ := filepath.Glob(clean + "-*"); len(left) != 0 {
		t.Fatalf("рядом с источником остались файлы: %v", left)
	}
	var tasks, notes int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM tasks), (SELECT count(*) FROM notifications)`).Scan(&tasks, &notes); err != nil {
		t.Fatal(err)
	}
	// Уведомление одно — перенесённое: триггер notify_watchers при вставке журнала молчал.
	var imported int
	if err := db.QueryRow(`SELECT count(*) FROM task_imports WHERE orig_key = 'OLD-1'`).Scan(&imported); err != nil || imported != 1 {
		t.Fatalf("след импорта не перенесён: %d %v", imported, err)
	}
	if tasks != 1 || notes != 1 {
		t.Fatalf("задач %d, уведомлений %d; ждали 1 и 1", tasks, notes)
	}
}

func TestImportRefusals(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		tweak []string
		want  []string
	}{
		{"момент не разбирается", []string{`UPDATE tasks SET created_at = 'вчера'`, `UPDATE projects SET created_at = ''`},
			[]string{"projects.created_at (key=infra)", "tasks.created_at (id=1)", "value(s)", "nothing was written"}},
		{"день не дата", []string{`UPDATE tasks SET due = '2026-02-30'`}, []string{"tasks.due (id=1)", "not a date"}},
		{"флаг не 0/1", []string{`UPDATE workflow_statuses SET queue = 2 WHERE key = 'done'`}, []string{"workflow_statuses.queue (id="}},
		{"висячая ссылка", []string{`INSERT INTO notifications (who, task_id, entry_id, kind, at) VALUES ('claude-x', 1, 999, 'watch', '2026-12-01T10:00:00.000Z')`},
			[]string{"notifications, row id=", "constraint notifications_entry_id_fkey"}},
		{"ограничение строже", []string{`UPDATE tasks SET title = ''`}, []string{"tasks, row id=1", "constraint tasks_title_check"}},
		{"схема SQLite старее", []string{fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations)-1)}, []string{"SQLite schema is at version"}},
		{"лишняя колонка в SQLite", []string{`ALTER TABLE labels ADD COLUMN extra text`}, []string{"labels.extra", "nothing was written"}},
		{"лишняя таблица в SQLite", []string{`CREATE TABLE stray (id integer)`}, []string{"stray"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := xferSource(t, c.tweak...)
			url, db := xferTarget(t)
			before := xferState(t, db)
			_, err := ImportSQLite(ctx, path, url, ImportOptions{})
			if err == nil {
				t.Fatal("перенос прошёл")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("в отказе нет %q: %v", w, err)
				}
			}
			if got := xferState(t, db); got != before {
				t.Errorf("отказ изменил цель")
			}
		})
	}

	path := xferSource(t)
	if _, err := ImportSQLite(ctx, filepath.Join(t.TempDir(), "нет.db"), "postgres://x@127.0.0.1:1/x", ImportOptions{}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("нет файла: %v", err)
	}
	url, db := xferTarget(t)
	if _, err := db.Exec(`DELETE FROM schema_version WHERE version = (SELECT max(version) FROM schema_version)`); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportSQLite(ctx, path, url, ImportOptions{}); err == nil || !strings.Contains(err.Error(), "doska -migrate") {
		t.Errorf("схема Postgres отстаёт: %v", err)
	}
}

// Доска, подключённая к цели под своей ролью, переносу мешает: отказ до TRUNCATE.
func TestImportRefusesWhileBoardConnected(t *testing.T) {
	ctx := context.Background()
	path := xferSource(t)
	target, db := xferTarget(t)
	raw := PgAdminURL(t)
	_, admin, _ := PgTemplate(raw)
	const pass = "import-test-pass"
	if _, err := admin.Exec(`ALTER ROLE taskboard_app LOGIN PASSWORD '` + pass + `'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(`ALTER ROLE taskboard_app NOLOGIN PASSWORD NULL`) })
	u, _ := url.Parse(target)
	u.User = url.UserPassword("taskboard_app", pass)
	board, err := OpenPG(u.String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	before := xferState(t, db)
	_, err = ImportSQLite(ctx, path, target, ImportOptions{DryRun: true})
	board.Close()
	if err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Fatalf("перенос при подключённой доске: %v", err)
	}
	if xferState(t, db) != before {
		t.Error("отказ изменил цель")
	}
}

// Сверка видит каждую разновидность порчи копии и называет таблицу и ключ.
func TestVerifyNamesWhatDiffers(t *testing.T) {
	ctx := context.Background()
	path := xferSource(t, `UPDATE tasks SET created_at = '2026-12-01 10:00:00', custom = '{"b": 1.0, "a": [1e2]}'`)
	url, db := xferTarget(t)
	if _, err := ImportSQLite(ctx, path, url, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ spoil, table, diff string }{
		"значение":           {`UPDATE entries SET text = text || ' ' WHERE kind = 'comment'`, "entries", "отличается: 1"},
		"NULL вместо пусто":  {`UPDATE tasks SET due = '2026-12-31'`, "tasks", "отличается: 1 (ключи: 1)"},
		"момент на микросек": {`UPDATE tasks SET updated_at = updated_at + interval '1 microsecond'`, "tasks", "отличается: 1"},
		"строка пропала":     {`DELETE FROM notifications`, "notifications", "нет в Postgres: 1"},
		"строка лишняя":      {`INSERT INTO labels (key, name, created_at) VALUES ('zz', 'zz', now())`, "labels", "лишняя в Postgres: 1 (ключи: zz)"},
		"json":               {`UPDATE tasks SET custom = '{"a": [100], "b": 2}'`, "tasks", "отличается: 1"},
	} {
		t.Run(name, func(t *testing.T) {
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(`SET LOCAL session_replication_role = replica`); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(c.spoil); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			rep, err := VerifySQLite(ctx, path, url)
			if !errors.Is(err, ErrImportMismatch) {
				t.Fatalf("сверка: %v", err)
			}
			found := false
			for _, tr := range rep.Tables {
				if tr.Table == c.table && !tr.OK() && strings.Contains(strings.Join(tr.Diffs, "\n"), c.diff) {
					found = true
				}
			}
			if !found {
				var b strings.Builder
				rep.Print(&b)
				t.Errorf("в отчёте нет %s «%s»:\n%s", c.table, c.diff, b.String())
			}
			// Вернуть копию в исходное состояние для следующего случая.
			if rep, err := ImportSQLite(ctx, path, url, ImportOptions{Replace: true}); err != nil || !rep.Committed {
				t.Fatalf("повторный перенос: %v", err)
			}
		})
	}
	// Последовательность позади номеров: следующая запись доски упёрлась бы в занятый id.
	if _, err := db.Exec(`SELECT setval(pg_get_serial_sequence('entries', 'id'), 1, false)`); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifySQLite(ctx, path, url)
	if !errors.Is(err, ErrImportMismatch) || rep.Checks[len(rep.Checks)-1].OK {
		t.Fatalf("отставшая последовательность не замечена: %v", err)
	}
}

// Цель без задач, но с пользователем: TRUNCATE стёр бы его молча — отказ, пока замену не разрешили явно.
func TestImportRefusesTargetWithUsersOnly(t *testing.T) {
	ctx := context.Background()
	path := xferSource(t)
	url, db := xferTarget(t)
	if _, err := db.Exec(`INSERT INTO users (username, author, created_at) VALUES ('ivan', 'ivan', now())`); err != nil {
		t.Fatal(err)
	}
	before := xferState(t, db)
	for _, dry := range []bool{true, false} {
		_, err := ImportSQLite(ctx, path, url, ImportOptions{DryRun: dry})
		if err == nil || !strings.Contains(err.Error(), "users: 1") || !strings.Contains(err.Error(), "-import-replace") {
			t.Fatalf("перенос поверх пользователя (пробный=%v): %v", dry, err)
		}
		if xferState(t, db) != before {
			t.Fatal("отказ изменил цель")
		}
	}
	if rep, err := ImportSQLite(ctx, path, url, ImportOptions{Replace: true}); err != nil || !rep.Committed {
		t.Fatalf("перенос с заменой: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM users WHERE username = 'ivan'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("после замены пользователь цели остался: %d, %v", n, err)
	}
}

// Доска под другой ролью: защита от переноса под работающей доской смотрит на названную роль.
func TestImportAppRoleIsConfigurable(t *testing.T) {
	ctx := context.Background()
	path := xferSource(t)
	target, db := xferTarget(t)
	if err := db.Ping(); err != nil { // соединение теста под ролью postgres открыто и держится в пуле
		t.Fatal(err)
	}
	if _, err := ImportSQLite(ctx, path, target, ImportOptions{DryRun: true, AppRole: "postgres"}); err == nil || !strings.Contains(err.Error(), "role postgres") {
		t.Fatalf("соединение теста под ролью postgres не замечено: %v", err)
	}
}

// Каждая таблица, непустая сразу после миграций, обязана быть в xferSeeded: иначе перенос в свежую
// базу откажет. Проверка сама найдёт посев будущей миграции.
func TestImportKnowsSeededTables(t *testing.T) {
	_, db := xferTarget(t)
	exists := map[string]bool{}
	for _, tb := range pgQueryStrings(t, db, `SELECT tablename::text FROM pg_tables WHERE schemaname = 'public'`) {
		exists[tb] = true
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ` + quoteIdent(tb)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 && !xferSeeded[tb] && !xferSkipTables[tb] {
			t.Errorf("миграции засевают %s (%d строк), а xferSeeded её не знает", tb, n)
		}
	}
	for tb := range xferSeeded {
		if !exists[tb] {
			t.Errorf("в xferSeeded нет такой таблицы схемы: %s", tb)
		}
	}
}

// Права источника приезжают вместо посева цели — без потерь и без второго набора строк.
func TestImportReplacesRoleSeed(t *testing.T) {
	path := xferSource(t,
		`INSERT INTO roles(key, name) VALUES ('tester', 'Tester')`,
		`DELETE FROM scheme_grants WHERE role = 'developer' AND permission = 'create'`,
		`INSERT INTO scheme_grants(scheme_id, permission, role) SELECT id, 'comment', 'tester' FROM permission_schemes`)
	url, db := xferTarget(t)
	const grants = `SELECT count(*)::text FROM scheme_grants`
	seeded := pgQueryStrings(t, db, grants)[0]
	if rep, err := ImportSQLite(context.Background(), path, url, ImportOptions{}); err != nil || !rep.Committed {
		t.Fatalf("перенос в свежую базу: %v", err)
	}
	for q, want := range map[string]string{
		`SELECT string_agg(key, ',' ORDER BY key) FROM roles`:                                         "administrator,developer,tester,viewer",
		`SELECT string_agg(name, ',') FROM permission_schemes`:                                        "Default",
		`SELECT string_agg(permission, ',') FROM scheme_grants WHERE role = 'tester'`:                 "comment",
		`SELECT count(*)::text FROM scheme_grants WHERE role = 'developer' AND permission = 'create'`: "0",
		grants: seeded, // одно право снято, одно добавлено
	} {
		if got := pgQueryStrings(t, db, q)[0]; got != want {
			t.Errorf("%s: %q, ожидалось %q", q, got, want)
		}
	}
}

// Права, настроенные в цели, — уже данные: без замены перенос их не стирает.
func TestImportRefusesChangedRoleSeed(t *testing.T) {
	path := xferSource(t)
	for table, q := range map[string]string{
		"roles":              `INSERT INTO roles(key, name) VALUES ('tester', 'Tester')`,
		"permission_schemes": `INSERT INTO permission_schemes(name) VALUES ('Closed')`,
		"scheme_grants":      `DELETE FROM scheme_grants WHERE role = 'developer' AND permission = 'create'`,
	} {
		t.Run(table, func(t *testing.T) {
			url, db := xferTarget(t)
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
			before := xferState(t, db)
			_, err := ImportSQLite(context.Background(), path, url, ImportOptions{})
			if err == nil || !strings.Contains(err.Error(), "("+table+": changed)") {
				t.Fatalf("перенос поверх изменённых прав: %v", err)
			}
			if xferState(t, db) != before {
				t.Error("отказ изменил цель")
			}
			if rep, err := ImportSQLite(context.Background(), path, url, ImportOptions{Replace: true}); err != nil || !rep.Committed {
				t.Fatalf("перенос с заменой: %v", err)
			}
		})
	}
}
