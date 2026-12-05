//go:build pg && !ui

package main

// Бэкенд тестов — Postgres (go test -tags pg; scripts/pg-test.sh поднимает контейнер и задаёт
// PG_TEST_URL — суперпользователь, нужен CREATE DATABASE). Каждый тест получает свою базу: копию
// шаблона с применёнными миграциями (CREATE DATABASE ... TEMPLATE — десятки миллисекунд против
// секунды на накатку схемы), так что тесты не мешают друг другу. Шаблон создаётся один раз на
// процесс и удаляется в TestMain.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const testBackendPG = true

var pgTpl struct {
	once  sync.Once
	name  string
	admin *sql.DB
	err   error
}

func pgAdminURL(t testing.TB) string {
	raw := os.Getenv("PG_TEST_URL")
	if raw == "" {
		t.Skip("PG_TEST_URL не задан: нужен Postgres (scripts/pg-test.sh)")
	}
	return raw
}

func pgDBURL(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic("PG_TEST_URL не разбирается") // сама ошибка печатала бы URL вместе с паролем
	}
	u.Path = "/" + name
	return u.String()
}

func pgRandName(prefix string) string {
	var b [6]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func pgTemplate(raw string) (string, *sql.DB, error) {
	pgTpl.once.Do(func() {
		admin, err := sql.Open("pgx", raw)
		if err != nil {
			pgTpl.err = err
			return
		}
		pgTpl.admin = admin
		name := pgRandName("tb_tpl_")
		if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
			pgTpl.err = fmt.Errorf("CREATE DATABASE: %w", err)
			return
		}
		pgTpl.name = name
		pgTpl.err = migratePG(context.Background(), pgDBURL(raw, name))
	})
	return pgTpl.name, pgTpl.admin, pgTpl.err
}

func TestMain(m *testing.M) {
	code := m.Run()
	if pgTpl.admin != nil {
		if pgTpl.name != "" {
			pgTpl.admin.Exec(`DROP DATABASE ` + pgTpl.name + ` WITH (FORCE)`)
		}
		pgTpl.admin.Close()
	}
	os.Exit(code)
}

// openMem открывает свежую пустую доску: новую базу Postgres из шаблона.
func openMem(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	s, err := openMemSeeded(t, archiveAfter)
	if err == nil {
		freeStandardWorkflow(t, s)
	}
	return s, err
}

// openMemSeeded — то же, но «Standard» остаётся таким, каким его оставили миграции (с переходами).
func openMemSeeded(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	raw := pgAdminURL(t)
	tpl, admin, err := pgTemplate(raw)
	if err != nil {
		t.Fatalf("шаблон базы: %v", err)
	}
	name := pgRandName("tb_t_")
	if _, err := admin.Exec(`CREATE DATABASE ` + name + ` TEMPLATE ` + tpl); err != nil {
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	st, err := OpenPG(pgDBURL(raw, name), archiveAfter)
	if err != nil {
		admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`)
		return nil, err
	}
	pgURLs.Store(st, pgDBURL(raw, name))
	t.Cleanup(func() {
		st.Close()
		admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`)
	})
	return st, nil
}

// skipPG пропускает тест на Postgres с причиной.
func skipPG(t testing.TB, reason string) {
	t.Helper()
	t.Skip("только SQLite: " + reason)
}

// openFile на Postgres: файла нет — доска открывается в свежей базе, путь и каталог снимков
// игнорируются. Тесты, которым нужен сам файл SQLite (перезапуск на том же пути, старая схема,
// VACUUM INTO), помечены skipPG.
func openFile(t testing.TB, _ string, archiveAfter time.Duration, _ ...string) (*Store, error) {
	t.Helper()
	return openMem(t, archiveAfter)
}

// pgURLs — адрес базы каждой открытой доски: шагу DOSKA-144 нужен путь миграции, а не голый SQL.
var pgURLs sync.Map

// applyStandardStep прогоняет шаг №4 миграций Postgres (DOSKA-144) на открытой базе: версия схемы
// отматывается на шаг назад, и migratePG накатывает его заново — как на живой базе.
func applyStandardStep(t testing.TB, s *Store) {
	t.Helper()
	u, ok := pgURLs.Load(s)
	if !ok {
		t.Fatal("доска открыта не через openMem")
	}
	if _, err := s.db.Exec(`DELETE FROM schema_version WHERE version >= 4`); err != nil {
		t.Fatal(err)
	}
	if err := migratePG(context.Background(), u.(string)); err != nil {
		t.Fatal(err)
	}
}
