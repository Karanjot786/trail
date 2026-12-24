package store

import (
	"log"
	"os"
	"time"
)

const (
	// walKeep is the size the write-ahead log shrinks to when SQLite starts it again (journal_size_limit). SQLite never
	// shrinks it by itself, so one large write would take its size on the disk until the next restart.
	walKeep = 16 << 20
	walLook = 10 * time.Second // how often the writer looks at its size
	walWait = time.Minute      // the pause after a try to empty it
)

// walMax is the size at which the writer empties the write-ahead log. SQLite starts it again only at a moment
// without readers, and while reports overlap there is none. A variable for the tests.
var walMax int64 = 4 * walKeep

// trimWAL empties the write-ahead log when it has grown over walMax. First the bulk is copied to the database without
// any lock on writers; the rest, which does stop them, then takes a moment, or at most the second that it waits
// for old reports to end.
func (s *Store) trimWAL() {
	if time.Now().Before(s.walNext) {
		return
	}
	s.walNext = time.Now().Add(walLook)
	fi, err := os.Stat(s.path + "-wal")
	if err != nil || fi.Size() <= walMax {
		return
	}
	s.walNext = time.Now().Add(walWait)
	conn, err := s.db.Conn(s.bg)
	if err != nil {
		return
	}
	defer conn.Close()
	for _, q := range []string{`PRAGMA wal_checkpoint(PASSIVE)`, `PRAGMA busy_timeout=1000`, `PRAGMA wal_checkpoint(TRUNCATE)`, `PRAGMA busy_timeout=5000`} {
		if _, err := conn.ExecContext(s.bg, q); err != nil && s.bg.Err() == nil {
			log.Printf("store: %s: %v", q, err)
		}
	}
}
