// Package store holds the dashboard's SQL behind typed methods, and the migrations. A few
// other places write SQL on this database: internal/lumasync (its own luma_* tables),
// internal/seed (the sample data), the development sign-in in internal/api, and small checks
// in cmd/dashboard and cmd/dashboard-backup. internal/archtest holds the rest to this.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/validate"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-sqlite3" // SQLite via cgo: the faster option for a single box
)

// Fold lower-cases text for case-insensitive matching. SQLite's own lower() folds only
// ASCII, so searches use this Unicode-aware function (registered as fold()) and fold the
// needle with the same code.
func Fold(s string) string { return strings.ToLower(s) }

// folded is fold() of a text column in SQL. What is only ASCII, which is nearly everything, SQLite's
// own lower() folds the same without a call into Go for every row.
func folded(text string) string {
	return `CASE WHEN length(` + text + `)=octet_length(` + text + `) THEN lower(` + text + `) ELSE fold(` + text + `) END`
}

const driverName = "sqlite3_fold"

func init() {
	sql.Register(driverName, &sqlite3.SQLiteDriver{ConnectHook: func(c *sqlite3.SQLiteConn) error {
		if err := c.RegisterFunc("instant_ms", func(s string) any {
			t, err := luma.ParseInstant(s)
			if err != nil {
				return nil
			}
			return t.UnixMilli()
		}, true); err != nil {
			return err
		}
		for name, field := range map[string]func(time.Time) int64{
			"instant_seconds":  func(t time.Time) int64 { return t.Unix() },
			"instant_fraction": func(t time.Time) int64 { return int64(t.Nanosecond()) },
		} {
			if err := c.RegisterFunc(name, func(s string) any {
				t, err := luma.ParseInstant(s)
				if err != nil {
					return nil
				}
				return field(t)
			}, true); err != nil {
				return err
			}
		}

		// app_is_email is the application's own email rule (validate.IsEmail), for migrations
		// that must judge stored text the way a request would be judged.
		if err := c.RegisterFunc("app_is_email", func(v any) bool {
			switch t := v.(type) {
			case string:
				return validate.IsEmail(t)
			case []byte:
				return validate.IsEmail(string(t))
			}
			return false // NULL and numbers are not addresses
		}, true); err != nil {
			return err
		}
		return c.RegisterFunc("fold", func(s string) string { return Fold(s) }, true)
	}})
}

//go:embed migrations/*.sql
var migrationFS embed.FS

// DB is one SQLite file opened twice: a single writer connection (so writes are serialised
// by the connection itself, not by lock errors) and a pool of read-only connections.
type DB struct {
	W     *sql.DB
	R     *sql.DB
	Path  string
	cache *queryCache

	unmigrated bool // opened by OpenUnmigrated
}

// queryCache stores only statements explicitly selected by read models. Their
// query strings are fixed code, never request input; arbitrary filters stay uncached.
type queryCache struct {
	mu    sync.Mutex
	stmts map[string]*sql.Stmt
}

// uriPath escapes the characters SQLite's URI parser treats specially ('%' starts an escape,
// '?' the query, '#' a fragment), so a literal filesystem path such as "go#1.db" opens that
// file and keeps the query parameters (mode=ro on the reader pool). Every other character,
// including Windows drive letters and separators, passes through unchanged.
var uriPath = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

func dsn(path string, params url.Values) string {
	return "file:" + uriPath.Replace(path) + "?" + params.Encode()
}

// Open opens (creating if needed) the database in WAL mode, applies pending migrations and
// returns the writer and reader handles.
func Open(path string) (*DB, error) { return open(path, true) }

// OpenUnmigrated is Open for a command that only saves rows: it never creates or migrates the
// database, and keeps its journal mode and statistics. Another version may have made the
// schema, so any query can fail (IsDatabaseError). Its writes don't settle the officer links,
// whose tables may be missing: write nothing here that a link depends on. A check that is due
// stays due for the server's next write.
func OpenUnmigrated(path string) (*DB, error) { return open(path, false) }

func open(path string, own bool) (*DB, error) {
	common := func(p url.Values) url.Values {
		p.Set("_busy_timeout", "5000")
		p.Set("_foreign_keys", "on")
		return p
	}
	wp := common(url.Values{})
	wp.Set("mode", "rw")
	if own {
		wp.Set("mode", "rwc")
		wp.Set("_journal_mode", "WAL")
	}
	wp.Set("_synchronous", "NORMAL")
	wp.Set("_txlock", "immediate")
	w, err := sql.Open(driverName, dsn(path, wp))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	if err := w.Ping(); err != nil {
		w.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if own {
		if err := migrate(context.Background(), w); err != nil {
			w.Close()
			return nil, err
		}
	}
	rp := common(url.Values{})
	rp.Set("mode", "ro")
	r, err := sql.Open(driverName, dsn(path, rp))
	if err != nil {
		w.Close()
		return nil, err
	}
	n := runtime.NumCPU() * 2
	if n < 4 {
		n = 4
	}
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	return &DB{W: w, R: r, Path: path, unmigrated: !own, cache: &queryCache{stmts: map[string]*sql.Stmt{}}}, nil
}

// Close checkpoints the WAL and closes both pools.
func (d *DB) Close() {
	if !d.unmigrated {
		_, _ = d.W.Exec(`PRAGMA optimize`)
	}
	d.CloseReadOnly()
	_ = d.W.Close()
}

// Ping checks that the database answers.
func (d *DB) Ping(ctx context.Context) error {
	var one int
	return d.R.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var unknown string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(group_concat(name, ', '), '') FROM (SELECT name FROM schema_migrations WHERE name NOT IN (SELECT value FROM json_each(?)) ORDER BY name)`, jsonList(names)).Scan(&unknown); err != nil {
		return err
	}
	if unknown != "" { // only a warning: going back to an older version on purpose must work
		slog.Warn("a newer version has changed this database; this version may not work with it", "unknown_migrations", unknown)
	}
	// Restore enforcement even if a migration fails. Open uses one writer connection.
	defer db.ExecContext(context.Background(), `PRAGMA foreign_keys=ON`)
	for _, name := range names {
		var done int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE name = ?`, name).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue
		}
		raw, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		// Table rebuilds must disable FK enforcement outside the transaction. The
		// single writer connection prevents another operation from borrowing it.
		if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for i, stmt := range strings.Split(string(raw), "--> statement-breakpoint") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %s statement %d: %w", name, i+1, err)
			}
		}
		if err := foreignKeyCheck(ctx, tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, name, time.Now().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=ON`); err != nil {
		return err
	}
	// Checked on every start, also when no migration ran: it finds a row that refers to a
	// missing one, whatever left it.
	if err := foreignKeyCheck(ctx, db); err != nil {
		return fmt.Errorf("after migrations: %w", err)
	}
	return nil
}

// foreignKeyCheck names the first row that refers to a missing one.
func foreignKeyCheck(ctx context.Context, q Q) error {
	var table, row, parent string
	err := q.QueryRowContext(ctx, `SELECT "table", COALESCE(rowid, '(no row id)'), parent FROM pragma_foreign_key_check LIMIT 1`).Scan(&table, &row, &parent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	return fmt.Errorf("foreign_key_check failed: %s row %s refers to a missing row in %s", table, row, parent)
}

// Q is what both *sql.DB and *sql.Tx offer; store methods run on either.
type Q interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// Queries is the typed method set, bound to the reader pool or to one write transaction.
type Queries struct {
	q       Q
	cache   *queryCache
	writing bool // in a write that can still be rolled back
}

// Writing says that what is read here may never be committed, so nothing may be kept of it.
func (q *Queries) Writing() bool { return q.writing }

// InTx says that everything read here is from one moment of the database, over one connection.
func (q *Queries) InTx() bool {
	_, ok := q.q.(*sql.Tx)
	return ok
}

// prepared returns the cached statement for query. Preparing can wait for a free
// connection, so it happens outside the lock.
func (q *Queries) prepared(ctx context.Context, query string) (*sql.Stmt, error) {
	q.cache.mu.Lock()
	stmt := q.cache.stmts[query]
	q.cache.mu.Unlock()
	if stmt != nil {
		return stmt, nil
	}
	stmt, err := q.q.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	q.cache.mu.Lock()
	first := q.cache.stmts[query]
	if first == nil {
		q.cache.stmts[query] = stmt
	}
	q.cache.mu.Unlock()
	if first != nil {
		defer stmt.Close() // can wait for a busy connection too
		return first, nil
	}
	return stmt, nil
}

// query reuses selected read-only statements. Transaction-bound Queries have no
// cache, keeping every statement on that transaction's snapshot/connection.
func (q *Queries) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if q.cache == nil {
		return q.q.QueryContext(ctx, query, args...)
	}
	stmt, err := q.prepared(ctx, query) //nolint:sqlclosecheck // cached; DB.Close closes it
	if err != nil {
		return nil, err
	}
	return stmt.QueryContext(ctx, args...)
}

func (q *Queries) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	if q.cache == nil {
		return q.q.QueryRowContext(ctx, query, args...)
	}
	stmt, err := q.prepared(ctx, query) //nolint:sqlclosecheck // cached; DB.Close closes it
	if err != nil {
		return q.q.QueryRowContext(ctx, query, args...)
	}
	return stmt.QueryRowContext(ctx, args...)
}

// Read returns queries bound to the reader pool.
func (d *DB) Read() *Queries { return &Queries{q: d.R, cache: d.cache} }

// ReadTx runs fn in one read transaction on the reader pool: in WAL mode every query fn
// makes sees the same snapshot, without taking the single writer connection.
func (d *DB) ReadTx(ctx context.Context, fn func(r *Queries) error) error {
	tx, err := d.R.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(&Queries{q: tx})
}

// Write runs fn in one IMMEDIATE transaction on the single writer connection and returns
// fn's error after rolling back; a nil error commits.
func (d *DB) Write(ctx context.Context, fn func(w *Queries) error) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	return d.runTx(ctx, tx, fn)
}

func (d *DB) runTx(ctx context.Context, tx *sql.Tx, fn func(w *Queries) error) error {
	// A panic in fn must not keep the single writer connection: roll back, then re-panic.
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	w := &Queries{q: tx, writing: true}
	err := fn(w)
	if err == nil && !d.unmigrated {
		err = w.settleOfficerLinks(ctx)
	}
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// WriteDurable is Write whose commit is on disk when it returns. The writer runs with
// synchronous=NORMAL, where a WAL commit can be lost at power loss; this transaction runs
// with synchronous=FULL, so a step that must not be undone by a crash (one that a later
// file change relies on) is flushed before the caller goes on.
func (d *DB) WriteDurable(ctx context.Context, fn func(w *Queries) error) error {
	conn, err := d.W.Conn(ctx) // the single writer connection, held throughout
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA synchronous=FULL`); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA synchronous=NORMAL`)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	return d.runTx(ctx, tx, fn)
}

// IsConflict reports whether err is SQLite refusing a write because of the data already
// there: a UNIQUE/PRIMARY KEY/FOREIGN KEY constraint or a trigger's RAISE(ABORT), which
// SQLite reports as SQLITE_CONSTRAINT. NOT NULL and CHECK failures are left out: handlers
// validate their input before writing, so one of those is a server bug, not a conflict the
// caller can resolve. It matches the driver's (extended) error code, not its text, so a
// network or "database is closed" error that happens to contain such words never matches.
func IsConflict(err error) bool {
	var se sqlite3.Error
	if !errors.As(err, &se) || se.Code != sqlite3.ErrConstraint {
		return false
	}
	switch se.ExtendedCode {
	case sqlite3.ErrConstraintNotNull, sqlite3.ErrConstraintCheck:
		return false
	}
	return true
}

// IsDatabaseError reports whether err comes from SQLite: another version's schema, a read-only
// disk, a damaged file.
func IsDatabaseError(err error) bool {
	var se sqlite3.Error
	return errors.As(err, &se)
}

// ErrNotFound is returned for a missing row.
var ErrNotFound = errors.New("not found")

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// jsonList is ids for json_each. A nil list becomes null, a row that no NOT IN gets past.
func jsonList(ids []string) string {
	raw, _ := json.Marshal(ids)
	return string(raw)
}

// exists reports whether SELECT 1 FROM `from` finds a row.
func (q *Queries) exists(ctx context.Context, from string, args ...any) (bool, error) {
	var found bool
	err := q.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+from+`)`, args...).Scan(&found)
	return found, err
}

// Exec runs a statement whose result nobody reads. Outside this package, only the sample
// data, internal/lumasync (its own tables) and the development sign-in call it; other code uses
// the typed methods.
func (q *Queries) Exec(ctx context.Context, query string, args ...any) error {
	_, err := q.q.ExecContext(ctx, query, args...)
	return err
}

// Conn is the connection or transaction behind q, for a package that keeps its own
// tables (lumasync) and must write inside the caller's transaction.
func (q *Queries) Conn() Q { return q.q }

// On binds typed queries to an explicit read transaction.
func On(q Q) *Queries { return &Queries{q: q} }

// OpenReadOnly opens an existing database for reading only: no writer, no migration, no
// file created. A read-only status command uses it while the server runs. Close it with
// CloseReadOnly.
func OpenReadOnly(path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	p := url.Values{}
	p.Set("_busy_timeout", "5000")
	p.Set("mode", "ro")
	r, err := sql.Open(driverName, dsn(path, p))
	if err != nil {
		return nil, err
	}
	if err := r.Ping(); err != nil {
		r.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &DB{R: r, Path: path, cache: &queryCache{stmts: map[string]*sql.Stmt{}}}, nil
}

// CloseReadOnly closes a database opened with OpenReadOnly.
func (d *DB) CloseReadOnly() {
	if d.cache != nil {
		d.cache.mu.Lock()
		for _, stmt := range d.cache.stmts {
			_ = stmt.Close()
		}
		// Keep the map usable: a reader finishing a concurrent prepare may still
		// insert its statement before the reader pool closes.
		d.cache.mu.Unlock()
	}
	_ = d.R.Close()
}
