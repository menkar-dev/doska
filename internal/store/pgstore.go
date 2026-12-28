package store

// Хранилище на Postgres: открытие, миграции, режим записи. Запросы — общие с SQLite
// (см. dialect.go), расхождения диалекта — в pgdriver.go и dialect.

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed schema_pg.sql schema_pg_002_triggers.sql schema_pg_003_search.sql schema_pg_005_fields.sql schema_pg_006_users.sql schema_pg_007_events.sql schema_pg_008_status_ids.sql schema_pg_009_drop_status.sql schema_pg_010_directory.sql schema_pg_011_roles.sql schema_pg_012_demo.sql schema_pg_013_member_refs.sql schema_pg_014_identities.sql schema_pg_015_agents.sql schema_pg_016_next_sprint.sql schema_pg_017_task_imports.sql
var pgSchemaFS embed.FS

// PgMigrations — файлы схемы по порядку; номер миграции — позиция + 1. Применённая миграция не
// правится: новая схема — новый файл в конец. Исключение — защиты повторного наката (тесты откатывают
// schema_version), не меняющие результат первого. Имя с префиксом pgGoStep — шаг на Go
// (pgGoSteps), а не файл.
var PgMigrations = []string{"schema_pg.sql", "schema_pg_002_triggers.sql", "schema_pg_003_search.sql", pgGoStep + "standard-workflow", "schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql", pgGoStep + "closed-sprint-tails", "schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql", pgGoStep + "journal-status-ids", "schema_pg_010_directory.sql", pgGoStep + "directory-agents", "schema_pg_011_roles.sql", pgGoStep + "project-roles", "schema_pg_012_demo.sql", pgGoStep + "member-refs", "schema_pg_014_identities.sql", "schema_pg_015_agents.sql", "schema_pg_016_next_sprint.sql", "schema_pg_017_task_imports.sql"}

const pgGoStep = "go:"

var pgGoSteps = map[string]func(context.Context, pgx.Tx) error{
	pgGoStep + "standard-workflow":   standardWorkflowPG,
	pgGoStep + "closed-sprint-tails": restoreClosedTailsPG,
	pgGoStep + "journal-status-ids":  journalStatusIDsPG,
	pgGoStep + "directory-agents":    seedAgentsPG,
	pgGoStep + "project-roles":       seedRolesPG,
	pgGoStep + "member-refs":         migrateMemberRefsPG,
}

// pgLockKey — ключ рекомендательной блокировки: миграции (сеанс) и запись Write() (транзакция) —
// разные ключи, но одно пространство int8 на базу.
const (
	pgLockMigrate = 727501
	pgLockWrite   = 727502
)

// ErrSchemaBehind — схема базы старее этого бинаря: миграции накатывает владелец схемы
// (doska -migrate), приложение под ролью taskboard_app (только DML) DDL не выполняет.
var ErrSchemaBehind = errors.New("the database schema is older than this binary")

// OpenPG открывает доску на Postgres по DATABASE_URL. DDL не выполняет и ничего не блокирует:
// только читает schema_version, так что служит и под ролью taskboard_app. Схема отстаёт —
// ErrSchemaBehind (накатить: doska -migrate под владельцем), опережает — ErrNewerSchema.
func OpenPG(url string, archiveAfter time.Duration) (*Store, error) {
	db, err := openPGDB(url)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("the database does not respond: %w", err)
	}
	var cur int
	var have bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('public.schema_version') IS NOT NULL`).Scan(&have); err != nil {
		db.Close()
		return nil, err
	}
	if have {
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(max(version), 0) FROM schema_version`).Scan(&cur); err != nil {
			db.Close()
			return nil, err
		}
	}
	switch {
	case cur > len(PgMigrations):
		db.Close()
		return nil, fmt.Errorf("%w: version %d, but this binary knows schemas up to #%d — update doska",
			ErrNewerSchema, cur, len(PgMigrations))
	case cur < len(PgMigrations):
		db.Close()
		return nil, fmt.Errorf("%w: version %d, #%d is required — apply migrations: doska -migrate "+
			"(as the schema owner, MIGRATE_DATABASE_URL)", ErrSchemaBehind, cur, len(PgMigrations))
	}
	pgTextCheck(ctx, db)
	s := &Store{DB: db, Dialect: pgDialect{}, f: pgDialect{}, Now: time.Now, archiveAfter: archiveAfter}
	if err := s.EnsureOwner(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("owner: %w", err)
	}
	return s, nil
}

// pgTextCheck проверяет, что поиск по тексту работает по-русски: ulower понижает кириллицу, а
// pg_trgm строит из неё триграммы. dump/restore или ручной CREATE OR REPLACE могли это
// испортить; только предупреждение в лог — падать на старте из-за локали нельзя.
func pgTextCheck(ctx context.Context, db *sql.DB) {
	var folds bool
	var trgm int
	if err := db.QueryRowContext(ctx, `SELECT ulower('Ж') = 'ж', COALESCE(cardinality(show_trgm('Жук')), 0)`).Scan(&folds, &trgm); err != nil {
		log.Printf("ПРЕДУПРЕЖДЕНИЕ: не удалось проверить текстовый поиск по-русски (нет миграции №3 или pg_trgm?): %v", err)
		return
	}
	if !folds {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: ulower() не понижает кириллицу — поиск по заголовку и описанию разойдётся с SQLite; " +
			"нужна база в UTF-8 с локалью, знающей регистр (docs/setup.ru.md)")
	}
	if trgm == 0 {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: pg_trgm не строит триграммы из кириллицы (LC_CTYPE базы C/POSIX?) — GIN-индекс поиска " +
			"для русского текста бесполезен, поиск идёт последовательным чтением; нужна UTF-8 ctype (docs/setup.ru.md)")
	}
}

// MigratePG накатывает недостающие миграции; нужен владелец схемы (DDL, CREATE ROLE в базовой схеме).
func MigratePG(ctx context.Context, url string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return errors.New("DATABASE_URL cannot be parsed") // сама ошибка могла бы напечатать пароль
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	// Одновременно стартующие экземпляры не должны применять схему наперегонки.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, pgLockMigrate); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, pgLockMigrate)
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version    integer     PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	var cur int
	if err := conn.QueryRow(ctx, `SELECT COALESCE(max(version), 0) FROM schema_version`).Scan(&cur); err != nil {
		return err
	}
	if cur == 0 {
		// База, на которую базовую схему накатили вручную (psql -f schema_pg.sql), — первая миграция есть.
		var have bool
		if err := conn.QueryRow(ctx, `SELECT to_regclass('public.tasks') IS NOT NULL AND to_regclass('public.flow_rev') IS NOT NULL`).Scan(&have); err != nil {
			return err
		}
		if have {
			if _, err := conn.Exec(ctx, `INSERT INTO schema_version(version) VALUES (1)`); err != nil {
				return err
			}
			cur = 1
		}
	}
	if cur > len(PgMigrations) {
		return fmt.Errorf("%w: version %d, but this binary knows schemas up to #%d — update doska",
			ErrNewerSchema, cur, len(PgMigrations))
	}
	fresh := cur == 0
	for i := cur; i < len(PgMigrations); i++ {
		step := pgGoSteps[PgMigrations[i]]
		var src []byte
		if step == nil {
			var err error
			if src, err = pgSchemaFS.ReadFile(PgMigrations[i]); err != nil {
				return err
			}
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if step != nil {
			err = step(ctx, tx)
		} else {
			// Без аргументов pgx шлёт простым протоколом — несколько операторов за раз.
			_, err = tx.Exec(ctx, string(src))
		}
		if err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("№%d (%s): %w", i+1, PgMigrations[i], err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_version(version) VALUES ($1)`, i+1); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	if fresh && slices.Contains(PgMigrations, "schema_pg_012_demo.sql") {
		_, err := conn.Exec(ctx, `INSERT INTO demo_state(id, state, at) VALUES (1, 'pending', $1) ON CONFLICT DO NOTHING`,
			time.Now().UTC().Format(TimeLayout))
		return err
	}
	return nil
}

// beginWrite открывает транзакцию записи: READ COMMITTED плюс рекомендательная блокировка,
// писатели идут строго по одному (как у SQLite), поэтому проверка цикла связей и вставка
// видят одно состояние, а повторять после serialization failure не нужно; читатели блокировку
// не берут. Блокировка защищает от второго экземпляра на той же базе — его запускать нельзя:
// уборка вложений гонится с Attach.
func (pgDialect) beginWrite(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(?)`, pgLockWrite); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func journalStatusIDsPG(ctx context.Context, tx pgx.Tx) error {
	st, err := journalStatusIDs(pgxRunner{ctx, tx})
	if err != nil {
		return err
	}
	logJournalIDs(st)
	return nil
}
