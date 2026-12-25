package api

import (
	"context"
	"database/sql/driver"

	"github.com/mattn/go-sqlite3"
)

// d1Connector opens the fake D1's SQLite with the limits D1 has, and with the fake's clock.
type d1Connector struct {
	f   *fakeD1
	dsn string
}

func (c d1Connector) Driver() driver.Driver {
	return &sqlite3.SQLiteDriver{ConnectHook: func(conn *sqlite3.SQLiteConn) error {
		for id, most := range map[int]int{
			sqlite3.SQLITE_LIMIT_LENGTH: 2_000_000, sqlite3.SQLITE_LIMIT_SQL_LENGTH: 100_000,
			sqlite3.SQLITE_LIMIT_COLUMN: 100, sqlite3.SQLITE_LIMIT_EXPR_DEPTH: 100,
			sqlite3.SQLITE_LIMIT_COMPOUND_SELECT: 5, sqlite3.SQLITE_LIMIT_VARIABLE_NUMBER: 100,
		} {
			conn.SetLimit(id, most)
		}
		return conn.RegisterFunc("unixepoch", func(string) int64 { return c.f.clock().Unix() }, false)
	}}
}

func (c d1Connector) Connect(context.Context) (driver.Conn, error) { return c.Driver().Open(c.dsn) }
