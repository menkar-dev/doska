//go:build !prod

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

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

var pgTpl struct {
	once  sync.Once
	name  string
	admin *sql.DB
	err   error
}

// CountQueries counts the statements of every store of the process until the returned function is called.
func CountQueries() func() int64 { return CountQueriesWith("") }

// CountQueriesWith counts only the statements that contain part.
func CountQueriesWith(part string) func() int64 {
	c := &counter{part: part}
	counted.Store(c)
	return func() int64 {
		counted.Store(nil)
		return c.n.Load()
	}
}

var pgURLs sync.Map

const noPGURL = "PG_TEST_URL is not set: the tests need Postgres (scripts/pg-test.sh starts a throw-away one)"

// PgTestMain is the TestMain of every package that opens a board: without Postgres it fails in one line, and it drops the template database afterwards.
func PgTestMain(m *testing.M) int {
	if os.Getenv("PG_TEST_URL") == "" {
		fmt.Fprintln(os.Stderr, noPGURL)
		return 1
	}
	standardWorkflowJSON = previousStandardJSON
	code := m.Run()
	if pgTpl.admin != nil {
		if pgTpl.name != "" {
			pgTpl.admin.Exec(`DROP DATABASE ` + pgTpl.name + ` WITH (FORCE)`)
		}
		pgTpl.admin.Close()
	}
	return code
}

func PgAdminURL(t testing.TB) string {
	t.Helper()
	raw := os.Getenv("PG_TEST_URL")
	if raw == "" {
		t.Fatal(noPGURL)
	}
	return raw
}

func PgDBURL(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic("PG_TEST_URL cannot be parsed") // the error itself would print the password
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
	pgTpl.once.Do(func() {
		ctx := context.Background()
		admin, err := sql.Open("pgx", raw)
		if err != nil {
			pgTpl.err = err
			return
		}
		pgTpl.admin = admin
		name := PgRandName("tb_tpl_")
		if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
			pgTpl.err = fmt.Errorf("CREATE DATABASE: %w", err)
			return
		}
		pgTpl.name = name
		// the migrations create a role, and the advisory lock of MigratePG is per database: packages running side by side take turns here
		lock, err := admin.Conn(ctx)
		if err != nil {
			pgTpl.err = err
			return
		}
		defer lock.Close()
		if _, err := lock.ExecContext(ctx, `SELECT pg_advisory_lock(727503)`); err != nil {
			pgTpl.err = err
			return
		}
		defer lock.ExecContext(ctx, `SELECT pg_advisory_unlock(727503)`)
		pgTpl.err = MigratePG(ctx, PgDBURL(raw, name))
	})
	return pgTpl.name, pgTpl.admin, pgTpl.err
}

// OpenMem opens a board in a database of its own, dropped after the test.
func OpenMem(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	s, err := openMemSeeded(t, archiveAfter)
	if err == nil {
		FreeStandardWorkflow(t, s)
	}
	return s, err
}

// openMemSeeded keeps «Standard» as the migrations left it (with transitions).
func openMemSeeded(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	ctx := context.Background()
	raw := PgAdminURL(t)
	tpl, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatalf("template database: %v", err)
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
		pgURLs.Delete(st)
		admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`)
	})
	return st, nil
}

// PgURL is the database of a board opened by OpenMem: to open it again, as a restart does.
func PgURL(t testing.TB, s *Store) string {
	t.Helper()
	u, ok := pgURLs.Load(s)
	if !ok {
		t.Fatal("the board was not opened by OpenMem")
	}
	return u.(string)
}

// pgxTx is a transaction of the kind the Go migration steps run in.
func pgxTx(t testing.TB, s *Store) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, PgURL(t, s))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(ctx); conn.Close(ctx) })
	return tx
}

func MustVal[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
