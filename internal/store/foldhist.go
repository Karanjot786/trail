package store

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	foldChunk       = 5000      // rowids scanned per transaction
	compactMaxBytes = 256 << 20 // the writer vacuums by itself up to this file size
	foldMaxWait     = 10 * time.Minute
)

var freeBytesFn = freeBytes // tests stub the free-space probe

func dbSize(db *sql.DB) (int64, error) {
	var n int64
	err := db.QueryRow(`SELECT page_count*page_size FROM pragma_page_count, pragma_page_size`).Scan(&n)
	return n, err
}

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// foldBegin prepares the history fold and reports whether chunks may run. It sets the end mark
// (rows above it were written after the last fold, e.g. by an older binary) and, on the very
// first run, takes the pre-fold backup. Until that is written it reports false.
func (s *Store) foldBegin() (bool, error) {
	if s.foldReady {
		return true, nil
	}
	done, isDone, err := setting(s.db, "fold_done")
	if err != nil {
		return false, err
	}
	_, started, err := setting(s.db, "fold_cursor")
	if err != nil {
		return false, err
	}
	if !started && !s.backedUp.Load() && os.Getenv("TRAIL_FOLD_NO_BACKUP") != "1" {
		if ok, err := s.backupFirst(); !ok {
			return false, err
		}
	}
	var maxID sql.NullInt64
	if err := s.db.QueryRow(`SELECT max(id) FROM events`).Scan(&maxID); err != nil {
		return false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	switch {
	case isDone && maxID.Int64 > atoi(done):
		// Rows written since the last fold: fold that range only.
		if _, err = tx.Exec(`DELETE FROM settings WHERE key='fold_done'`); err == nil {
			err = setSetting(tx, "fold_cursor", done)
		}
		if err == nil {
			err = setSetting(tx, "fold_end", fmt.Sprint(maxID.Int64))
		}
	case !isDone && !started:
		err = setSetting(tx, "fold_cursor", "0")
		if err == nil {
			err = setSetting(tx, "fold_end", fmt.Sprint(maxID.Int64))
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	s.foldReady = err == nil
	return s.foldReady, err
}

// backupFirst reports whether the pre-fold backup is there, and starts the copy when it is not. The copy takes
// minutes on a big database: it runs off the writer goroutine so that Flush keeps going.
func (s *Store) backupFirst() (bool, error) {
	if s.backingUp.Load() {
		return false, nil
	}
	const skip = "or set TRAIL_FOLD_NO_BACKUP=1 to fold without a backup"
	if err := s.backupErr; err != nil { // of the last try; written before backingUp went false
		s.backupErr = nil
		return false, fmt.Errorf("history fold paused, trying again: %w (%s)", err, skip)
	}
	if ok, err := backupCurrent(s.db, s.path+".pre-fold"); ok || err != nil {
		return ok, err
	}
	size, err := dbSize(s.db)
	if err != nil {
		return false, err
	}
	free, known := freeBytesFn(filepath.Dir(s.path))
	if !known || float64(free) < 1.2*float64(size) {
		return false, fmt.Errorf("history fold paused: need %d MB free for the backup at %s.pre-fold; free space %s", size*12/10>>20+1, s.path, skip)
	}
	s.backingUp.Store(true)
	s.bwg.Go(func() {
		defer s.backingUp.Store(false)
		if _, err := backupFn(s.bg, s.db, s.path); err != nil {
			s.backupErr = err
			return
		}
		s.backedUp.Store(true)
	})
	return false, nil
}

// foldStep folds one rowid range of engage rows into their pageviews. One transaction also
// advances the cursor, so a crash resumes where it stopped, and max() makes a repeat a no-op.
// Engage rows with no pageview stay. It returns true once the end mark is reached.
func (s *Store) foldStep(chunk int64) (bool, error) {
	cur, started, err := setting(s.db, "fold_cursor")
	if err != nil {
		return false, err
	}
	endS, _, err := setting(s.db, "fold_end")
	if err != nil {
		return false, err
	}
	if _, isDone, _ := setting(s.db, "fold_done"); isDone || !started {
		return isDone, nil
	}
	lo, end := atoi(cur), atoi(endS)
	hi := min(lo+chunk, end)
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	steps := []struct {
		q    string
		args []any
	}{
		{`DROP TABLE IF EXISTS temp.m`, nil},
		{`CREATE TEMP TABLE m AS SELECT g.id AS gid, coalesce(
			(SELECT p.id FROM events p WHERE p.site_id=g.site_id AND p.session_id=g.session_id
				AND p.type='pageview' AND p.path=g.path AND p.ts<=g.ts ORDER BY p.ts DESC, p.id DESC LIMIT 1),
			(SELECT p.id FROM events p WHERE p.site_id=g.site_id AND p.session_id=g.session_id
				AND p.type='pageview' AND p.path=g.path AND p.ts>g.ts AND p.ts<=g.ts+5000 ORDER BY p.ts, p.id LIMIT 1)) AS pid,
			g.engaged_ms AS em, g.scroll_pct AS sc, g.ts AS gts
			FROM events g WHERE g.id>? AND g.id<=? AND g.type='engage' AND g.session_id<>'' AND g.agent=''`, []any{lo, hi}},
		{`UPDATE events SET engaged_ms=max(engaged_ms, x.em), scroll_pct=max(scroll_pct, x.sc), dwell_ms=max(dwell_ms, x.gts-events.ts)
			FROM (SELECT pid, max(em) AS em, max(sc) AS sc, max(gts) AS gts FROM m WHERE pid IS NOT NULL GROUP BY pid) x WHERE events.id=x.pid`, nil},
		{`DELETE FROM events WHERE id IN (SELECT gid FROM m WHERE pid IS NOT NULL)`, nil},
		{`DROP TABLE temp.m`, nil},
	}
	for _, st := range steps {
		if _, err := tx.Exec(st.q, st.args...); err != nil {
			return false, fmt.Errorf("fold chunk: %w", err)
		}
	}
	if err := setSetting(tx, "fold_cursor", fmt.Sprint(hi)); err != nil {
		return false, err
	}
	finished := hi >= end
	if finished {
		if err := setSetting(tx, "fold_done", fmt.Sprint(end)); err != nil {
			return false, err
		}
	}
	return finished, tx.Commit()
}

// foldTick is one unit of background work on the history: a fold chunk, then a chunk of region names, then, once
// that is all done, a single VACUUM to give the freed pages back (small files only). After a failure it waits, longer each
// time, and logs the reason once.
func (s *Store) foldTick() {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed || s.foldFinished || time.Now().Before(s.foldNext) {
		return
	}
	progress, err := s.foldWork()
	if progress {
		s.foldWait, s.foldSaid = 0, ""
	}
	if err == nil || s.bg.Err() != nil {
		return
	}
	s.foldWait = min(max(2*s.foldWait, time.Second), foldMaxWait)
	s.foldNext = time.Now().Add(s.foldWait)
	if msg := err.Error(); msg != s.foldSaid {
		s.foldSaid = msg
		log.Printf("store: %s", msg)
	}
}

// foldWork does the next unit and reports whether it got further.
func (s *Store) foldWork() (progress bool, err error) {
	if ok, err := s.foldBegin(); !ok {
		return false, err
	}
	_, before, err := setting(s.db, "fold_done")
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	done, err := s.foldStep(foldChunk)
	s.mu.Unlock()
	if err != nil {
		return false, fmt.Errorf("history fold: %w", err)
	}
	if done && !before {
		log.Printf("store: history fold done")
	}
	if !done {
		return true, nil
	}
	if more, err := s.nameRegions(foldChunk); more || err != nil {
		return more, err
	}
	s.foldFinished = true
	s.compactOnce()
	return true, nil
}

// compactOnce runs the one VACUUM after the fold, unless the file is large or the disk too full for it. Then the log
// says so at each start, until "trail compact" has run.
func (s *Store) compactOnce() {
	if _, ok, err := setting(s.db, "fold_compacted"); ok || err != nil {
		return
	}
	size, err := dbSize(s.db)
	if err != nil {
		return
	}
	need, err := compactRoom(s.db, s.path)
	if size > compactMaxBytes || err != nil {
		if err == nil {
			err = fmt.Errorf("it needs %d MB free", need>>20+1)
		}
		log.Printf(`store: run "trail compact" in a quiet hour to return space to disk: %v`, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if _, err := s.db.ExecContext(s.bg, `VACUUM`); err != nil {
		log.Printf("store: compact: %v", err)
		return
	}
	_ = setSetting(s.db, "fold_compacted", "1")
}

// compactRoom reports how much free space next to path a VACUUM needs, and an error when there is less. VACUUM builds
// the new database in the temp directory and copies it into the write-ahead log, so on one disk it needs
// the live data twice.
func compactRoom(db *sql.DB, path string) (need int64, err error) {
	var live int64
	if err := db.QueryRow(`SELECT (page_count-freelist_count)*page_size
		FROM pragma_page_count, pragma_freelist_count, pragma_page_size`).Scan(&live); err != nil {
		return 0, err
	}
	live += live/20 + 1<<20 // frame headers, and what arrives meanwhile
	dir, tmp := filepath.Dir(path), sqliteTempDir()
	need = live
	if sameDisk(dir, tmp) {
		need = 2 * live
	} else if free, ok := freeBytesFn(tmp); ok && free < uint64(live) {
		return need, fmt.Errorf("it needs %d MB free in the temp directory %s", live>>20+1, tmp)
	}
	if free, ok := freeBytesFn(dir); ok && free < uint64(need) {
		return need, fmt.Errorf("it needs %d MB free next to %s", need>>20+1, path)
	}
	return need, nil
}

const (
	compactWait  = 30 * time.Second       // how long Compact goes on trying to empty the write-ahead log
	compactPause = 500 * time.Millisecond // between two tries, for the writers that a try holds up
)

// Compact runs VACUUM on the database at path, returning freed pages to the disk. It needs about
// twice as much free space as the file holds data.
func Compact(path string) error {
	s, err := Open(path)
	if err != nil {
		return err
	}
	defer s.Close()
	if _, err := compactRoom(s.db, path); err != nil {
		return fmt.Errorf("compact: %w", err)
	}
	if _, err := s.db.Exec(`VACUUM`); err != nil {
		return fmt.Errorf("compact: %w", err)
	}
	// The new pages are in the write-ahead log. While a server uses the database, nothing else moves them into
	// the file, and the file keeps its size and what was deleted from it. The server itself does, when it sees how large
	// the log has become (trimWAL): two cannot do it at once, and SQLite turns the second away without any wait. So this
	// tries again until the server is done, or a report that was running.
	err = EmptyWAL(s.bg, s.db)
	for end := time.Now().Add(compactWait); err != nil && time.Now().Before(end); err = EmptyWAL(s.bg, s.db) {
		time.Sleep(compactPause)
	}
	if err != nil {
		log.Printf("compact: %v. The file may keep its old size and what was deleted from it: run it again", err)
	}
	return setSetting(s.db, "fold_compacted", "1")
}

// Unfold turns folded pageviews back into pageview plus engage row pairs, the shape older
// binaries read, and returns how many engage rows it inserted. The pageview's engagement
// columns are reset, so a second run finds nothing to do. The marks of the work on the history go too: the
// next newer binary starts over, with a backup of what the older one has added.
func Unfold(db *sql.DB) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`INSERT INTO events (site_id, ts, type, anon_id, session_id, user_id, host, path, route,
			utm_source, utm_medium, utm_campaign, utm_term, utm_content, referrer_host, referrer_url, name, props,
			engaged_ms, scroll_pct, country, region, city, device, browser, os, is_bot, env, retry, agent, agent_via, geo_src)
		SELECT site_id, ts+dwell_ms, 'engage', anon_id, session_id, user_id, host, path, route,
			utm_source, utm_medium, utm_campaign, utm_term, utm_content, referrer_host, referrer_url, '', '',
			engaged_ms, scroll_pct, country, region, city, device, browser, os, is_bot, env, 0, agent, agent_via, geo_src
		FROM events p WHERE type='pageview' AND (engaged_ms>0 OR dwell_ms>0 OR scroll_pct>0) AND NOT EXISTS (
			SELECT 1 FROM events g WHERE g.site_id=p.site_id AND g.session_id=p.session_id AND g.type='engage'
			AND g.path=p.path AND g.ts=p.ts+p.dwell_ms)`)
	if err != nil {
		return 0, fmt.Errorf("unfold: %w", err)
	}
	n, _ := res.RowsAffected()
	if _, err := tx.Exec(`UPDATE events SET dwell_ms=0, engaged_ms=0, scroll_pct=0 WHERE type='pageview' AND (engaged_ms>0 OR dwell_ms>0 OR scroll_pct>0)`); err != nil {
		return 0, fmt.Errorf("unfold: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM settings WHERE key IN ('fold_cursor', 'fold_end', 'fold_done', 'fold_compacted', 'regions_named')`); err != nil {
		return 0, fmt.Errorf("unfold: %w", err)
	}
	return int(n), tx.Commit()
}
