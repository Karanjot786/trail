package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
)

// ErrBackup is returned when the copy that an upgrade left cannot be cleaned.
var ErrBackup = errors.New("cannot clean the upgrade backup")

// PurgeBackup deletes the rows of site from tables in the copy of db that the upgrade to the
// folded history made (<file>.pre-fold), if it is still there. The rest of the copy stays, for a
// rollback of the other sites.
func PurgeBackup(db *sql.DB, tables []string, site string) error {
	var path string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		return fmt.Errorf("purge the upgrade backup: %w", err)
	}
	path += ".pre-fold"
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	b, err := sql.Open("sqlite", "file:"+url.PathEscape(path)+"?mode=rw&_pragma=busy_timeout(5000)&_pragma=secure_delete(ON)")
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrBackup, path, err)
	}
	defer b.Close()
	tx, err := b.Begin()
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrBackup, path, err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	for _, table := range tables {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			return fmt.Errorf("%w %s: %w", ErrBackup, path, err)
		}
		if n == 0 {
			continue
		}
		// security: table names are the caller's fixed list, never input.
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE site_id=?`, site); err != nil {
			return fmt.Errorf("%w %s: %w", ErrBackup, path, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w %s: %w", ErrBackup, path, err)
	}
	return nil
}

// EmptyWAL moves the write-ahead log into the database and cuts it, so that what was deleted is
// not left in it either. Writers wait meanwhile, at most the second it gives old reports to end;
// if they do not, SQLite writes over the log later, and removes it at a clean stop.
func EmptyWAL(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, q := range []string{`PRAGMA wal_checkpoint(PASSIVE)`, `PRAGMA busy_timeout=1000`, `PRAGMA wal_checkpoint(TRUNCATE)`, `PRAGMA busy_timeout=5000`} {
		if _, e := conn.ExecContext(ctx, q); e != nil {
			err = fmt.Errorf("%s: %w", q, e)
		}
	}
	return err
}
