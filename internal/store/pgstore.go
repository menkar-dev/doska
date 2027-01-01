package store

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

//go:embed schema_pg.sql schema_pg_002_triggers.sql schema_pg_003_search.sql schema_pg_005_fields.sql schema_pg_006_users.sql schema_pg_007_events.sql schema_pg_008_status_ids.sql schema_pg_009_drop_status.sql schema_pg_010_directory.sql schema_pg_011_roles.sql schema_pg_012_demo.sql schema_pg_013_member_refs.sql schema_pg_014_identities.sql schema_pg_015_agents.sql schema_pg_016_next_sprint.sql schema_pg_017_task_imports.sql schema_pg_018_runs.sql schema_pg_019_assignee.sql schema_pg_020_agent_tokens.sql schema_pg_021_launch_tokens.sql schema_pg_022_git.sql schema_pg_023_github.sql schema_pg_024_git_servers.sql schema_pg_025_author.sql schema_pg_026_simple_mode.sql schema_pg_027_board_columns.sql schema_pg_028_second_step.sql schema_pg_029_usage.sql schema_pg_030_extensions.sql schema_pg_031_extension_settings.sql schema_pg_032_draft_sprint.sql schema_pg_033_extension_answers.sql schema_pg_034_extension_checks.sql schema_pg_035_custom_fields.sql schema_pg_036_field_config.sql schema_pg_037_dictionaries.sql schema_pg_038_issue_types.sql schema_pg_039_user_lang.sql
var pgSchemaFS embed.FS

// Номер миграции — позиция + 1. Применённая миграция не правится, новая схема — новый файл в конец; исключение — защиты повторного наката, не меняющие результат первого.
var PgMigrations = []string{"schema_pg.sql", "schema_pg_002_triggers.sql", "schema_pg_003_search.sql", pgGoStep + "standard-workflow", "schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql", pgGoStep + "closed-sprint-tails", "schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql", pgGoStep + "journal-status-ids", "schema_pg_010_directory.sql", pgGoStep + "directory-agents", "schema_pg_011_roles.sql", pgGoStep + "project-roles", "schema_pg_012_demo.sql", pgGoStep + "member-refs", "schema_pg_014_identities.sql", "schema_pg_015_agents.sql", "schema_pg_016_next_sprint.sql", "schema_pg_017_task_imports.sql", "schema_pg_018_runs.sql", pgGoStep + "branch-catch-up", pgGoStep + "assignee-link", pgGoStep + "split-rights", "schema_pg_020_agent_tokens.sql", pgGoStep + "assignee-role", "schema_pg_021_launch_tokens.sql", pgGoStep + "ready-matrix", "schema_pg_022_git.sql", "schema_pg_023_github.sql", "schema_pg_024_git_servers.sql", pgGoStep + "author-link", pgGoStep + "standard-scheme", "schema_pg_026_simple_mode.sql", "schema_pg_027_board_columns.sql", "schema_pg_028_second_step.sql", "schema_pg_029_usage.sql", "schema_pg_030_extensions.sql", "schema_pg_031_extension_settings.sql", "schema_pg_032_draft_sprint.sql", "schema_pg_033_extension_answers.sql", "schema_pg_034_extension_checks.sql", "schema_pg_035_custom_fields.sql", "schema_pg_036_field_config.sql", "schema_pg_037_dictionaries.sql", "schema_pg_038_issue_types.sql", "schema_pg_039_user_lang.sql"}

const pgGoStep = "go:"

var pgGoSteps = map[string]func(context.Context, pgx.Tx) error{
	pgGoStep + "standard-workflow":   standardWorkflowPG,
	pgGoStep + "closed-sprint-tails": restoreClosedTailsPG,
	pgGoStep + "journal-status-ids":  journalStatusIDsPG,
	pgGoStep + "directory-agents":    seedAgentsPG,
	pgGoStep + "project-roles":       seedRolesPG,
	pgGoStep + "member-refs":         migrateMemberRefsPG,
	pgGoStep + "branch-catch-up":     catchUpPG,
	pgGoStep + "assignee-link":       migrateAssigneeLinkPG,
	pgGoStep + "split-rights":        migrateSplitRightsPG,
	pgGoStep + "assignee-role":       migrateAssigneeRolePG,
	pgGoStep + "ready-matrix":        migrateReadyMatrixPG,
	pgGoStep + "author-link":         migrateAuthorLinkPG,
	pgGoStep + "standard-scheme":     migrateStandardSchemePG,
}

// Bases that ran the launch branch used numbers 20 and 21 for other files and skipped these.
func catchUpPG(ctx context.Context, tx pgx.Tx) error {
	for _, name := range []string{"schema_pg_016_next_sprint.sql", "schema_pg_017_task_imports.sql"} {
		src, err := pgSchemaFS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(src)); err != nil {
			return err
		}
	}
	return nil
}

// Разные ключи миграций и записи, но одно пространство int8 на базу.
const (
	pgLockMigrate = 727501
	pgLockWrite   = 727502
)

// Миграции накатывает владелец схемы: у роли taskboard_app только DML.
var ErrSchemaBehind = errors.New("the database schema is older than this binary")

// HoldsBoard reports whether the database has any project or issue. It only reads, so it also works before the migrations.
func HoldsBoard(ctx context.Context, url string) (bool, error) {
	db, err := openPGDB(url)
	if err != nil {
		return false, err
	}
	defer db.Close()
	var held bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('public.tasks') IS NOT NULL AND to_regclass('public.projects') IS NOT NULL`).Scan(&held); err != nil || !held {
		return false, err
	}
	err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tasks) OR EXISTS (SELECT 1 FROM projects)`).Scan(&held)
	return held, err
}

// DDL не выполняет и ничего не блокирует, так что служит и под ролью taskboard_app.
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
	s := &Store{DB: db, Now: time.Now, archiveAfter: archiveAfter}
	if err := s.EnsureOwner(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("owner: %w", err)
	}
	return s, nil
}

// dump/restore или ручной CREATE OR REPLACE могли это испортить; только предупреждение — падать на старте из-за локали нельзя.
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
	if !fresh {
		if err := conn.QueryRow(ctx, `SELECT to_regclass('public.fresh_init') IS NOT NULL`).Scan(&fresh); err != nil {
			return err
		}
	}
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
		if err == nil && fresh {
			err = freshStepPG(ctx, tx, i)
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
	return nil
}

// Новая доска помечена таблицей fresh_init с первой миграции до последней: прерванное создание продолжается как новое.
func freshStepPG(ctx context.Context, tx pgx.Tx, i int) error {
	if i == 0 {
		if _, err := tx.Exec(ctx, `CREATE TABLE fresh_init(x INTEGER)`); err != nil {
			return err
		}
	}
	if i != len(PgMigrations)-1 {
		return nil
	}
	if err := adoptReadyMatrix(pgxRunner{ctx, tx}); err != nil {
		return err
	}
	if slices.Contains(PgMigrations, pgGoStep+"author-link") {
		if err := addStandardRights(pgxRunner{ctx, tx}); err != nil {
			return err
		}
	}
	if slices.Contains(PgMigrations, "schema_pg_020_agent_tokens.sql") {
		if _, err := tx.Exec(ctx, freshSharedSQL); err != nil {
			return err
		}
	}
	if slices.Contains(PgMigrations, "schema_pg_012_demo.sql") {
		if _, err := tx.Exec(ctx, `INSERT INTO demo_state(id, state, at) VALUES (1, 'pending', $1) ON CONFLICT DO NOTHING`,
			time.Now().UTC().Format(TimeLayout)); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DROP TABLE fresh_init`)
	return err
}

func journalStatusIDsPG(ctx context.Context, tx pgx.Tx) error {
	st, err := journalStatusIDs(pgxRunner{ctx, tx})
	if err != nil {
		return err
	}
	logJournalIDs(st)
	return nil
}
