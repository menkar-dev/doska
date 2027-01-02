package store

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

//go:embed schema.sql schema_048_user_lang.sql
var pgSchemaFS embed.FS

// schema.sql is the database of 0.12.0, whose schema had this number.
const baseSchema = 47

// Steps after schema.sql: the first one is number baseSchema + 1. An applied step is never changed.
var PgMigrations = []string{"schema_048_user_lang.sql"}

// SchemaVersion is the number of the schema this binary works with.
func SchemaVersion() int { return baseSchema + len(PgMigrations) }

// Different keys for migrations and writes, in one int8 space per database.
const (
	pgLockMigrate = 727501
	pgLockWrite   = 727502
)

// Only the schema owner migrates: taskboard_app has DML only.
var ErrSchemaBehind = errors.New("the database schema is older than this binary")

var ErrTooOldSchema = errors.New("the database is from a version before 0.12.0: update the board to 0.12.0 first, then to this version")

// Runs no DDL and takes no lock, so it works as taskboard_app too.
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
	case cur > SchemaVersion():
		db.Close()
		return nil, fmt.Errorf("%w: version %d, but this binary knows schemas up to #%d — update doska",
			ErrNewerSchema, cur, SchemaVersion())
	case cur < SchemaVersion():
		db.Close()
		return nil, fmt.Errorf("%w: version %d, #%d is required — apply migrations: doska -migrate "+
			"(as the schema owner, MIGRATE_DATABASE_URL)", ErrSchemaBehind, cur, SchemaVersion())
	}
	pgTextCheck(ctx, db)
	s := &Store{DB: db, Now: time.Now, archiveAfter: archiveAfter}
	if err := s.EnsureOwner(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("owner: %w", err)
	}
	return s, nil
}

// A dump and restore or a manual CREATE OR REPLACE can break this. Warns only: locale must not stop the start.
func pgTextCheck(ctx context.Context, db *sql.DB) {
	var folds bool
	var trgm int
	if err := db.QueryRowContext(ctx, `SELECT ulower('Ж') = 'ж', COALESCE(cardinality(show_trgm('Жук')), 0)`).Scan(&folds, &trgm); err != nil {
		log.Printf("ПРЕДУПРЕЖДЕНИЕ: не удалось проверить текстовый поиск по-русски (нет миграции №3 или pg_trgm?): %v", err)
		return
	}
	if !folds {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: ulower() не понижает кириллицу — поиск по заголовку и описанию не найдёт русский текст в другом регистре; " +
			"нужна база в UTF-8 с локалью, знающей регистр (docs/setup.ru.md)")
	}
	if trgm == 0 {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: pg_trgm не строит триграммы из кириллицы (LC_CTYPE базы C/POSIX?) — GIN-индекс поиска " +
			"для русского текста бесполезен, поиск идёт последовательным чтением; нужна UTF-8 ctype (docs/setup.ru.md)")
	}
}

func MigratePG(ctx context.Context, url string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return errors.New("DATABASE_URL cannot be parsed") // the error itself could print the password
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	// Instances that start together must not apply the schema at once.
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
	if cur < baseSchema {
		var board bool
		if err := conn.QueryRow(ctx, `SELECT to_regclass('public.tasks') IS NOT NULL`).Scan(&board); err != nil {
			return err
		}
		if board {
			return fmt.Errorf("%w (schema %d)", ErrTooOldSchema, cur)
		}
	}
	if cur > SchemaVersion() {
		return fmt.Errorf("%w: version %d, but this binary knows schemas up to #%d — update doska",
			ErrNewerSchema, cur, SchemaVersion())
	}
	if cur < baseSchema {
		if err := migrateStep(ctx, conn, baseSchema, "schema.sql", applyStandardWorkflow); err != nil {
			return err
		}
		cur = baseSchema
	}
	for i := cur - baseSchema; i < len(PgMigrations); i++ {
		if err := migrateStep(ctx, conn, baseSchema+i+1, PgMigrations[i], nil); err != nil {
			return err
		}
	}
	return nil
}

// A step and its number are one transaction, so a step cut short runs again from its beginning.
func migrateStep(ctx context.Context, conn *pgx.Conn, number int, file string, then func(context.Context, pgx.Tx) error) error {
	src, err := pgSchemaFS.ReadFile(file)
	if err != nil {
		return err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// With no arguments pgx uses the simple protocol, which takes several statements.
	if _, err := tx.Exec(ctx, string(src)); err != nil {
		return fmt.Errorf("№%d (%s): %w", number, file, err)
	}
	if then != nil {
		if err := then(ctx, tx); err != nil {
			return fmt.Errorf("№%d (%s): %w", number, file, err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_version(version) VALUES ($1)`, number); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
