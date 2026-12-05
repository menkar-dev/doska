package main

// Хранилище на Postgres (DOSKA-125): открытие, миграции, режим записи. Запросы — общие с SQLite
// (см. dialect.go), расхождения диалекта — в pgdriver.go и dialect.

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed schema_pg.sql schema_pg_002_triggers.sql schema_pg_003_search.sql schema_pg_005_fields.sql
var pgSchemaFS embed.FS

// pgMigrations — файлы схемы по порядку; номер миграции — позиция + 1. Первая — базовая схема
// (DOSKA-124), остальные — обычные миграции поверх неё. Применённая миграция не правится: новая
// схема — новый файл в конец списка. Каждая применяется в своей транзакции и записывается в
// schema_version; под рабочей базой миграции крутятся ролью-владельцем схемы (README).
//
// Имя с префиксом pgGoStep — не файл, а шаг на Go (pgGoSteps): данные, которые лежат в одном описании
// на оба бэкенда (DOSKA-144, standard_workflow.json), а не копией в SQL.
var pgMigrations = []string{"schema_pg.sql", "schema_pg_002_triggers.sql", "schema_pg_003_search.sql", pgGoStep + "standard-workflow", "schema_pg_005_fields.sql"}

const pgGoStep = "go:"

var pgGoSteps = map[string]func(context.Context, pgx.Tx) error{
	pgGoStep + "standard-workflow": standardWorkflowPG,
}

// pgLockKey — ключ рекомендательной блокировки: миграции (сеанс) и запись write() (транзакция) —
// разные ключи, но одно пространство int8 на базу.
const (
	pgLockMigrate = 727501
	pgLockWrite   = 727502
)

// ErrSchemaBehind — схема базы старее этого бинаря: миграции накатывает владелец схемы
// (doska -migrate), приложение под ролью taskboard_app (только DML) DDL не выполняет.
var ErrSchemaBehind = errors.New("the database schema is older than this binary")

// OpenPG открывает доску на Postgres по DATABASE_URL. DDL не выполняет и ничего не блокирует: только
// читает schema_version, так что служит и под ролью taskboard_app. Схема отстаёт — ErrSchemaBehind
// (накатить: doska -migrate под владельцем, MIGRATE_DATABASE_URL), опережает — ErrNewerSchema.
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
	case cur > len(pgMigrations):
		db.Close()
		return nil, fmt.Errorf("%w: version %d, but this binary knows schemas up to #%d — update doska",
			ErrNewerSchema, cur, len(pgMigrations))
	case cur < len(pgMigrations):
		db.Close()
		return nil, fmt.Errorf("%w: version %d, #%d is required — apply migrations: doska -migrate "+
			"(as the schema owner, MIGRATE_DATABASE_URL)", ErrSchemaBehind, cur, len(pgMigrations))
	}
	pgTextCheck(ctx, db)
	return &Store{db: db, d: pgDialect{}, f: pgDialect{}, now: time.Now, archiveAfter: archiveAfter}, nil
}

// pgTextCheck — дешёвая проверка, что поиск по тексту в этой базе работает по-русски: ulower понижает
// кириллицу (иначе JQL по title/description расходится с SQLite) и pg_trgm строит из неё триграммы (иначе
// GIN-индекс бесполезен и поиск идёт последовательным чтением — ответ верный, но медленный). Миграция №3 проверяет
// первое один раз, а dump/restore в другую базу или ручной CREATE OR REPLACE могли это испортить. Только
// предупреждение в лог: доска важнее поиска, падать на старте из-за локали нельзя.
func pgTextCheck(ctx context.Context, db *sql.DB) {
	var folds bool
	var trgm int
	if err := db.QueryRowContext(ctx, `SELECT ulower('Ж') = 'ж', COALESCE(cardinality(show_trgm('Жук')), 0)`).Scan(&folds, &trgm); err != nil {
		log.Printf("ПРЕДУПРЕЖДЕНИЕ: не удалось проверить текстовый поиск по-русски (нет миграции №3 или pg_trgm?): %v", err)
		return
	}
	if !folds {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: ulower() не понижает кириллицу — поиск по заголовку и описанию разойдётся с SQLite; " +
			"нужна база в UTF-8 с локалью, знающей регистр (README, «Postgres в эксплуатации»)")
	}
	if trgm == 0 {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: pg_trgm не строит триграммы из кириллицы (LC_CTYPE базы C/POSIX?) — GIN-индекс поиска " +
			"для русского текста бесполезен, поиск идёт последовательным чтением; нужна UTF-8 ctype (README)")
	}
}

// migratePG накатывает недостающие миграции; нужен владелец схемы (DDL, CREATE ROLE в базовой схеме).
func migratePG(ctx context.Context, url string) error {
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
	if cur > len(pgMigrations) {
		return fmt.Errorf("%w: version %d, but this binary knows schemas up to #%d — update doska",
			ErrNewerSchema, cur, len(pgMigrations))
	}
	for i := cur; i < len(pgMigrations); i++ {
		step := pgGoSteps[pgMigrations[i]]
		var src []byte
		if step == nil {
			var err error
			if src, err = pgSchemaFS.ReadFile(pgMigrations[i]); err != nil {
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
			return fmt.Errorf("№%d (%s): %w", i+1, pgMigrations[i], err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_version(version) VALUES ($1)`, i+1); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

// beginWrite открывает транзакцию записи. Postgres: READ COMMITTED плюс рекомендательная блокировка
// на транзакцию — писатели идут строго по одному (как у SQLite с единственным соединением и s.mu),
// поэтому проверка цикла связей и вставка видят одно состояние, а повторять после serialization
// failure не нужно; читатели блокировки не берут и пул не простаивает. В одном процессе порядок уже
// даёт s.mu; блокировка защищает от второго экземпляра на той же базе (его запускать нельзя: уборка
// вложений гонится с Attach, README) и от ручной записи.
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
