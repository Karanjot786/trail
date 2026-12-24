package query

import (
	"context"
	"database/sql"
	"errors"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// DB is the database the reports read: a *sql.DB, or Bound's view of one for a single request.
type DB interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// Bound returns db with every statement tied to ctx: when ctx ends (the caller went away, or
// its time ran out) a running statement is interrupted and returns an error, and later ones do
// not start. Every report takes its database as a DB, so a caller that passes Bound(ctx, db)
// makes the whole report stop with its request. Use it for reads; a write should finish.
func Bound(ctx context.Context, db *sql.DB) DB { return boundDB{ctx, db} }

type boundDB struct {
	ctx context.Context
	db  *sql.DB
}

func (b boundDB) Query(q string, args ...any) (*sql.Rows, error) {
	return b.db.QueryContext(b.ctx, q, args...)
}

func (b boundDB) QueryRow(q string, args ...any) *sql.Row {
	return b.db.QueryRowContext(b.ctx, q, args...)
}

func (b boundDB) Exec(q string, args ...any) (sql.Result, error) {
	return b.db.ExecContext(b.ctx, q, args...)
}

// rootDB is the database behind db: db itself or the one Bound wraps, nil for any other DB.
func rootDB(db DB) *sql.DB {
	switch d := db.(type) {
	case *sql.DB:
		return d
	case boundDB:
		return d.db
	}
	return nil
}

// Stopped reports whether err is a statement cut short because its context ended, not a fault
// of the database: the context's own error, or SQLite's "interrupted".
func Stopped(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code()&0xff == sqlite3.SQLITE_INTERRUPT
}
