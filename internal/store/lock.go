package store

import (
	"errors"
	"fmt"
	"os"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Serve marks the database at path as served by this process, with a lock on <path>.lock that ends with the process.
// other is true when another process already serves it. Where files cannot be locked it reports nothing.
func Serve(path string) (release func(), other bool) {
	f, other := lockFile(path+".lock", os.O_CREATE)
	return func() { _ = f.Close() }, other // Close on a nil file is an error, no more
}

// Served reports whether a server has the database at path open.
func Served(path string) bool {
	f, held := lockFile(path+".lock", 0)
	_ = f.Close()
	return held
}

func isUnwritable(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && (se.Code()&0xff == sqlite3.SQLITE_READONLY || se.Code()&0xff == sqlite3.SQLITE_CANTOPEN)
}

// openError names the database in an error from opening it. SQLite only says "readonly database" or "unable to open database
// file", and the usual cause is a restored file that belongs to root.
func openError(path string, err error) error {
	if isUnwritable(err) {
		return fmt.Errorf("open %s: %w: the user that runs Trail (uid %d) must be able to write this file, the -wal and -shm files next to it and their directory; after a restore, give them back to that user with chown", path, err, os.Getuid())
	}
	return fmt.Errorf("open %s: %w", path, err)
}
