package main

// Драйвер Postgres для общего кода запросов (DOSKA-125): pgx/v5 (stdlib поверх пула database/sql) в
// тонкой обёртке. Она закрывает расхождения, которые нельзя решить в самих запросах (слой 1 в dialect.go):
//
//   - плейсхолдеры ? и ?N -> $n (rebind) — общий код пишется в стиле SQLite; ?? — литеральный ?;
//     запрос с маркером pgNative идёт мимо rebind (родной SQL Postgres, параметры $n);
//   - timestamptz и date читаются строками прежних форматов (timeLayout / dateLayout), как лежали в
//     SQLite: остальной код сравнивает и разбирает их как строки; относится и к Prepare;
//   - сеанс в UTC.
//
// Типы, функции и ошибки остаются родными для Postgres. Что в запросе различается по существу —
// не сюда, а в dialect или Features (dialect.go).

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// pgNative — маркер запроса, написанного на родном SQL Postgres: такой запрос уходит в pgx как есть,
// без rebind, а параметры в нём — сразу $1, $2. Нужен там, где в тексте встречается ? как оператор
// (jsonb ?, ?|, ?&) или вообще всё, что общий путь не должен трогать. Маркер ставится первым в тексте.
// Фрагмент, который встраивается в общий запрос (условие JQL), маркера не имеет и пишется с ?.
const pgNative = "/*pg*/"

// rebind переводит ? и ?N в $n. Не трогаются строки '...' и "...", комментарии -- и /* */, а также
// $$...$$. Литеральный знак вопроса в общем пути пишется как ?? (на выходе один ?). Голый ? получает номер
// на единицу больше наибольшего уже встретившегося — как в SQLite. Запрос с маркером pgNative возвращается
// как есть.
func rebind(q string) string {
	if strings.HasPrefix(strings.TrimLeft(q, " \t\r\n"), pgNative) || !strings.Contains(q, "?") {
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
		case c == '/' && i+1 < len(q) && q[i+1] == '*':
			j := strings.Index(q[i+2:], "*/")
			if j < 0 {
				j = len(q) - i - 2
			} else {
				j += 2
			}
			b.WriteString(q[i : i+2+j])
			i += 2 + j
		case c == '$' && i+1 < len(q) && q[i+1] == '$':
			j := strings.Index(q[i+2:], "$$")
			if j < 0 {
				j = len(q) - i - 2
			} else {
				j += 2
			}
			b.WriteString(q[i : i+2+j])
			i += 2 + j
		case c == '?' && i+1 < len(q) && q[i+1] == '?':
			b.WriteByte('?')
			i += 2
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

func (c *pgConn) Prepare(q string) (driver.Stmt, error) {
	st, err := c.inner.Prepare(rebind(q))
	if err != nil {
		return nil, err
	}
	return &pgStmt{st}, nil
}
func (c *pgConn) Close() error                          { return c.inner.Close() }
func (c *pgConn) Begin() (driver.Tx, error)             { return c.inner.Begin() } //nolint:staticcheck

func (c *pgConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	st, err := c.inner.(driver.ConnPrepareContext).PrepareContext(ctx, rebind(q))
	if err != nil {
		return nil, err
	}
	return &pgStmt{st}, nil
}

func (c *pgConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	return c.inner.(driver.ConnBeginTx).BeginTx(ctx, o)
}

func (c *pgConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	return c.inner.(driver.ExecerContext).ExecContext(ctx, rebind(q), args)
}

func (c *pgConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.inner.(driver.QueryerContext).QueryContext(ctx, rebind(q), args)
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

// pgStmt — подготовленный запрос: его строки проходят ту же обёртку, что и у обычных запросов.
type pgStmt struct{ driver.Stmt }

func (s *pgStmt) Query(args []driver.Value) (driver.Rows, error) {
	rows, err := s.Stmt.Query(args) //nolint:staticcheck
	if err != nil {
		return nil, err
	}
	return newPGRows(rows), nil
}

func (s *pgStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return newPGRows(rows), nil
}

func (s *pgStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
}

type pgRows struct {
	driver.Rows
	names func(int) string // имя типа колонки из драйвера
	kinds []byte // 't' — момент, 'd' — календарный день, 0 — как есть
}

func newPGRows(r driver.Rows) driver.Rows {
	p := &pgRows{Rows: r, kinds: make([]byte, len(r.Columns()))}
	if tn, ok := r.(driver.RowsColumnTypeDatabaseTypeName); ok {
		p.names = tn.ColumnTypeDatabaseTypeName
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

// ColumnTypeDatabaseTypeName пробрасывается, чтобы rows.ColumnTypes() не беднел.
func (p *pgRows) ColumnTypeDatabaseTypeName(i int) string {
	if p.names == nil {
		return ""
	}
	return p.names(i)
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
		return nil, fmt.Errorf("DATABASE_URL cannot be parsed") // сама ошибка могла бы напечатать пароль
	}
	// Сеанс в UTC: даты и моменты без зоны в запросах не должны зависеть от часового пояса сервера.
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	db := sql.OpenDB(pgConnector{stdlib.GetConnector(*cfg)})
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}
