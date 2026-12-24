package store

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
)

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

// setting reads one settings value.
func setting(db *sql.DB, key string) (string, bool, error) {
	var v []byte
	err := db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("setting %s: %w", key, err)
	}
	return string(v), true, nil
}

func setSetting(q execer, key, value string) error {
	if _, err := q.Exec(`INSERT OR REPLACE INTO settings(key, value) VALUES(?, ?)`, key, []byte(value)); err != nil {
		return fmt.Errorf("set %s: %w", key, err)
	}
	return nil
}

// backupFn is backup; tests swap it to slow the copy.
var backupFn = backup

// backup copies the database to <dbPath>.pre-fold with VACUUM INTO, a read transaction, so
// ingest keeps writing. The copy is written to <dst>.tmp and renamed, so the final name only
// ever holds a complete copy; an existing one is kept and returned untouched.
func backup(db *sql.DB, dbPath string) (string, error) {
	dst := dbPath + ".pre-fold"
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp) // left by an interrupted run
	if _, err := db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("backup to %s: %w", dst, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("backup to %s: %w", dst, err)
	}
	return dst, nil
}

// EngageKey is the 32-byte key that seals visit tokens, created once per database.
func (s *Store) EngageKey() []byte {
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return nil
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES('engage_key', ?)`, fresh); err != nil {
		return nil
	}
	var k []byte
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key='engage_key'`).Scan(&k); err != nil || len(k) != 32 {
		return nil
	}
	return k
}

// foldTargetSQL picks the pageview an engage belongs to: the latest one of its session and
// path at or before it. It runs through events_site_session_ts; the unary plus on type keeps the
// planner off events_site_type_ts, which would walk every pageview of the site before ts.
const foldTargetSQL = `SELECT id FROM events WHERE site_id=? AND session_id=? AND +type='pageview' AND path=? AND ts<=?
	ORDER BY ts DESC, id DESC LIMIT 1`

// foldUpdateSQL merges an engage into its pageview. dwell_ms is how long the page stayed
// active, and reports take a session's length from it: the time from the pageview to its last
// engage. An engage is sent however late the page is looked at again, so when more than the
// 30 idle minutes that end a session passed since the page was last active (ts+dwell_ms), not
// counting the time read since, the visitor was away: only the time read is added, never the
// hours a tab sat hidden. Every right-hand side reads the row as it was before the update.
// ?1 is the engaged time, ?2 the scroll depth, ?3 the engage's ts; foldTargetSQL takes the rest.
const foldUpdateSQL = `UPDATE events SET engaged_ms=max(engaged_ms,?1), scroll_pct=max(scroll_pct,?2),
	dwell_ms=CASE WHEN ?3-ts-dwell_ms-max(?1-engaged_ms,0)>1800000
		THEN dwell_ms+max(?1-engaged_ms,0) ELSE max(dwell_ms,?3-ts) END
	WHERE id=(` + foldTargetSQL + `)`

// foldEngage merges e into its pageview row and reports whether one absorbed it. An engage with
// no session, or no matching pageview, is left for the caller to store as a row.
func foldEngage(upd *sql.Stmt, e Event) (bool, error) {
	// An agent's engage can upgrade how the session was verified, which only its own row carries.
	if e.SessionID == "" || e.Agent != "" {
		return false, nil
	}
	res, err := upd.Exec(e.EngagedMs, e.ScrollPct, e.TS, e.SiteID, e.SessionID, e.Path, e.TS)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetFold turns folding engage events into their pageview on (the default) or off.
func (s *Store) SetFold(on bool) { s.noFold.Store(!on) }
