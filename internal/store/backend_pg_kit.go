//go:build !prod && pg && !ui

package store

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

var PgTpl struct {
	once  sync.Once
	Name  string
	Admin *sql.DB
	err   error
}

func PgAdminURL(t testing.TB) string {
	raw := os.Getenv("PG_TEST_URL")
	if raw == "" {
		t.Skip("PG_TEST_URL не задан: нужен Postgres (scripts/pg-test.sh)")
	}
	return raw
}

func PgDBURL(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic("PG_TEST_URL не разбирается") // сама ошибка печатала бы URL вместе с паролем
	}
	u.Path = "/" + name
	return u.String()
}

func PgRandName(prefix string) string {
	var b [6]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func PgTemplate(raw string) (string, *sql.DB, error) {
	ctx := context.Background()
	PgTpl.once.Do(func() {
		admin, err := sql.Open("pgx", raw)
		if err != nil {
			PgTpl.err = err
			return
		}
		PgTpl.Admin = admin
		name := PgRandName("tb_tpl_")
		if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
			PgTpl.err = fmt.Errorf("CREATE DATABASE: %w", err)
			return
		}
		PgTpl.Name = name
		PgTpl.err = MigratePG(context.Background(), PgDBURL(raw, name))
	})
	return PgTpl.Name, PgTpl.Admin, PgTpl.err
}

// OpenMem открывает свежую пустую доску: новую базу Postgres из шаблона.
func OpenMem(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	s, err := openMemSeeded(t, archiveAfter)
	if err == nil {
		FreeStandardWorkflow(t, s)
	}
	return s, err
}

// openMemSeeded — то же, но «Standard» остаётся таким, каким его оставили миграции (с переходами).
func openMemSeeded(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	ctx := context.Background()
	t.Helper()
	raw := PgAdminURL(t)
	tpl, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatalf("шаблон базы: %v", err)
	}
	name := PgRandName("tb_t_")
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name+` TEMPLATE `+tpl); err != nil {
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	st, err := OpenPG(PgDBURL(raw, name), archiveAfter)
	if err != nil {
		admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`)
		return nil, err
	}
	pgURLs.Store(st, PgDBURL(raw, name))
	t.Cleanup(func() {
		st.Close()
		admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`)
	})
	return st, nil
}

// SkipPG пропускает тест на Postgres с причиной.
func SkipPG(t testing.TB, reason string) {
	t.Helper()
	t.Skip("только SQLite: " + reason)
}

// OpenFile на Postgres: файла нет — доска открывается в свежей базе, путь и каталог
// снимков игнорируются.
func OpenFile(t testing.TB, _ string, archiveAfter time.Duration, _ ...string) (*Store, error) {
	t.Helper()
	return OpenMem(t, archiveAfter)
}

// pgURLs — адрес базы каждой открытой доски: шагу нужен путь миграции, а не голый SQL.
var pgURLs sync.Map
