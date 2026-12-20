package yukino_orm

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
)

var (
	ErrNotFound      = sql.ErrNoRows
	ErrTableRequired = errors.New("orm: table required")
	ErrMissingWhere  = errors.New("orm: use Where or AllowAll for a table-wide write")
)

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Engine struct {
	db     *sql.DB
	runner executor
}

// NewEngine opens a path, a file: URI or a private :memory: database.
func NewEngine(ctx context.Context, dsn string) (*Engine, error) {
	path, raw, _ := strings.Cut(dsn, "?")
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("orm: SQLite data source required")
	}
	opts, err := url.ParseQuery(raw)
	if err != nil {
		return nil, err
	}
	if !opts.Has("_foreign_keys") && !opts.Has("_fk") {
		opts.Set("_foreign_keys", "on")
	}
	if !opts.Has("_busy_timeout") && !opts.Has("_timeout") {
		opts.Set("_busy_timeout", "5000")
	}
	db, err := sql.Open("sqlite", path+"?"+opts.Encode())
	if err != nil {
		return nil, err
	}
	// A private in-memory database belongs to exactly one connection.
	if path == ":memory:" || path == "file::memory:" || opts.Get("mode") == "memory" {
		db.SetMaxOpenConns(1)
	}
	if err = db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Engine{db: db, runner: db}, nil
}

func (e *Engine) Close() error {
	if e == nil || e.db == nil {
		return nil
	}
	if e.runner != e.db {
		return errors.New("orm: cannot close a transaction engine")
	}
	return e.db.Close()
}

// DB returns the underlying pool. Exec and Query use the active transaction.
func (e *Engine) DB() *sql.DB { return e.db }
func (e *Engine) Exec(ctx context.Context, statement string, args ...any) (sql.Result, error) {
	return e.runner.ExecContext(ctx, statement, args...)
}

func (e *Engine) Query(ctx context.Context, statement string, args ...any) (*sql.Rows, error) {
	return e.runner.QueryContext(ctx, statement, args...)
}

func (e *Engine) Table(name string) *Query {
	q := &Query{engine: e, table: name}
	if name == "" {
		q.err = ErrTableRequired
	} else {
		q.checkName(name)
	}
	return q
}

func (e *Engine) Model(model any) *Query { return e.Table(TableName(model)) }

// Transaction commits on success and rolls back on errors and panics.
func (e *Engine) Transaction(ctx context.Context, fn func(*Engine) error) error {
	if e.runner != e.db {
		return errors.New("orm: nested transaction")
	}
	if fn == nil {
		return errors.New("orm: transaction callback required")
	}
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(&Engine{db: e.db, runner: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func (e *Engine) NextSequence(ctx context.Context, name string) (int64, error) {
	if strings.TrimSpace(name) == "" {
		return 0, errors.New("orm: sequence name required")
	}
	if _, err := e.Exec(ctx, "CREATE TABLE IF NOT EXISTS yukino_sequences (name TEXT PRIMARY KEY, value INTEGER NOT NULL)"); err != nil {
		return 0, err
	}
	var value int64
	const stmt = `INSERT INTO yukino_sequences (name, value) VALUES (?, 1)
		ON CONFLICT(name) DO UPDATE SET value = value + 1
		RETURNING value`
	err := e.runner.QueryRowContext(ctx, stmt, name).Scan(&value)
	return value, err
}
