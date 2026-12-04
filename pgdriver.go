package main

// Драйвер Postgres для общего кода запросов (DOSKA-125): pgx/v5 (stdlib поверх пула соединений
// database/sql) в тонкой обёртке, которая прячет расхождения диалекта ниже запроса:
//
//   - плейсхолдеры ? и ?N -> $n (rebind) — код запросов пишется один раз, в стиле SQLite;
//   - timestamptz и date читаются строками прежнего формата (timeLayout / dateLayout), как лежали в
//     SQLite: остальной код сравнивает и разбирает их как строки;
//   - булевы читаются как есть (bool), числа — как числа.
//
// Всё остальное (типы, функции, ошибки) — родное для Postgres и общее подмножество SQL.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// rebind переводит ? и ?N в $n. Строки в одинарных и двойных кавычках и комментарии не трогаются.
// Голый ? получает номер на единицу больше наибольшего уже встретившегося — как в SQLite.
func rebind(q string) string {
	if !strings.Contains(q, "?") {
		return q
	}
	var b strings.Builder
	b.Grow(len(q) + 8)
	maxN := 0
	for i := 0; i < len(q); {
		c := q[i]
		switch {
		case c == '\'' || c == '"':
			j := i + 1
			for j < len(q) {
				if q[j] == c {
					if j+1 < len(q) && q[j+1] == c { // удвоенная кавычка внутри строки
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j < len(q) {
				j++
			}
			b.WriteString(q[i:j])
			i = j
		case c == '-' && i+1 < len(q) && q[i+1] == '-':
			j := strings.IndexByte(q[i:], '\n')
			if j < 0 {
				j = len(q) - i
			}
			b.WriteString(q[i : i+j])
			i += j
		case c == '?':
			j := i + 1
			for j < len(q) && q[j] >= '0' && q[j] <= '9' {
				j++
			}
			n := 0
			if j > i+1 {
				n, _ = strconv.Atoi(q[i+1 : j])
			} else {
				n = maxN + 1
			}
			if n > maxN {
				maxN = n
			}
			b.WriteString("$" + strconv.Itoa(n))
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

var rebindCache sync.Map // string -> string

func rebindCached(q string) string {
	if v, ok := rebindCache.Load(q); ok {
		return v.(string)
	}
	r := rebind(q)
	rebindCache.Store(q, r)
	return r
}

type pgConnector struct{ inner driver.Connector }

func (c pgConnector) Connect(ctx context.Context) (driver.Conn, error) {
	cn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &pgConn{cn}, nil
}

func (c pgConnector) Driver() driver.Driver { return c.inner.Driver() }

// pgConn перенаправляет всё в соединение pgx, подменяя текст запроса и обёртывая строки результата.
type pgConn struct{ inner driver.Conn }

func (c *pgConn) Prepare(q string) (driver.Stmt, error) { return c.inner.Prepare(rebindCached(q)) }
func (c *pgConn) Close() error                          { return c.inner.Close() }
func (c *pgConn) Begin() (driver.Tx, error)             { return c.inner.Begin() } //nolint:staticcheck

func (c *pgConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	return c.inner.(driver.ConnPrepareContext).PrepareContext(ctx, rebindCached(q))
}

func (c *pgConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	return c.inner.(driver.ConnBeginTx).BeginTx(ctx, o)
}

func (c *pgConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.inner.(driver.ExecerContext).ExecContext(ctx, rebindCached(q), args)
}

func (c *pgConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.inner.(driver.QueryerContext).QueryContext(ctx, rebindCached(q), args)
	if err != nil {
		return nil, err
	}
	return newPGRows(rows), nil
}

func (c *pgConn) Ping(ctx context.Context) error { return c.inner.(driver.Pinger).Ping(ctx) }

func (c *pgConn) ResetSession(ctx context.Context) error {
	if r, ok := c.inner.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *pgConn) IsValid() bool {
	if v, ok := c.inner.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *pgConn) CheckNamedValue(nv *driver.NamedValue) error {
	return c.inner.(driver.NamedValueChecker).CheckNamedValue(nv)
}

type pgRows struct {
	driver.Rows
	kinds []byte // 't' — момент, 'd' — календарный день, 0 — как есть
}

func newPGRows(r driver.Rows) driver.Rows {
	p := &pgRows{Rows: r, kinds: make([]byte, len(r.Columns()))}
	if tn, ok := r.(driver.RowsColumnTypeDatabaseTypeName); ok {
		for i := range p.kinds {
			switch tn.ColumnTypeDatabaseTypeName(i) {
			case "TIMESTAMPTZ", "TIMESTAMP":
				p.kinds[i] = 't'
			case "DATE":
				p.kinds[i] = 'd'
			}
		}
	}
	return p
}

func (p *pgRows) Next(dest []driver.Value) error {
	if err := p.Rows.Next(dest); err != nil {
		return err
	}
	for i, v := range dest {
		if t, ok := v.(time.Time); ok {
			switch p.kinds[i] {
			case 'd':
				dest[i] = t.Format(dateLayout)
			default:
				dest[i] = t.UTC().Format(timeLayout)
			}
		}
	}
	return nil
}

// openPGDB открывает пул соединений с Postgres по URL.
func openPGDB(url string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL не разбирается") // сама ошибка могла бы напечатать пароль
	}
	db := sql.OpenDB(pgConnector{stdlib.GetConnector(*cfg)})
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}
