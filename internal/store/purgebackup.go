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

// CheckBackup reports why PurgeBackup could not clean the copy that the upgrade to the folded history
// made of db (<file>.pre-fold): it is damaged, may not be written, or the disk is too full. It is quick.
func CheckBackup(ctx context.Context, db *sql.DB) error {
	return withBackup(db, func(b *sql.DB, path string) error {
		if _, err := b.ExecContext(ctx, `DELETE FROM sites WHERE id=''`); err != nil { // a write that changes nothing
			return err
		}
		_, err := compactRoom(b, path)
		return err
	})
}

// PurgeBackup deletes site and its rows in tables from that copy, if it is still there. The rest of the
// copy stays, for a rollback of the other sites.
func PurgeBackup(ctx context.Context, db *sql.DB, tables []string, site string) error {
	return withBackup(db, func(b *sql.DB, _ string) error {
		tx, err := b.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }() // no-op after Commit
		if _, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id=?`, site); err != nil {
			return err
		}
		for _, table := range tables {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			// security: table names are the caller's fixed list, never input.
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE site_id=?`, site); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		// v0.2.0 left copies of rows in the unused parts of pages. Only a rebuild removes those.
		_, err = b.ExecContext(ctx, `VACUUM`)
		return err
	})
}

// withBackup runs f on that copy, or does nothing when there is none.
func withBackup(db *sql.DB, f func(b *sql.DB, path string) error) error {
	var path string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		return fmt.Errorf("find the upgrade backup: %w", err)
	}
	path += ".pre-fold"
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	b, err := sql.Open("sqlite", "file:"+url.PathEscape(path)+"?mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=secure_delete(ON)")
	if err == nil {
		defer b.Close()
		err = f(b, path)
	}
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrBackup, path, err)
	}
	return nil
}

// EmptyWAL moves the write-ahead log into the database and cuts it, so that what was deleted is
// not left in it either. Writers wait meanwhile, at most the second it gives old reports to end;
// if they do not, that is the error, and SQLite writes over the log later or removes it at a clean stop.
func EmptyWAL(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, q := range []string{`PRAGMA wal_checkpoint(PASSIVE)`, `PRAGMA busy_timeout=1000`} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	var busy bool
	var frames, moved int
	err = conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &moved)
	if err == nil && busy { // SQLite says so in the row, not as an error
		err = errors.New("the database was in use")
	}
	if err != nil {
		err = fmt.Errorf("empty the write-ahead log: %w", err)
	}
	_, e := conn.ExecContext(ctx, `PRAGMA busy_timeout=5000`)
	return errors.Join(err, e)
}
