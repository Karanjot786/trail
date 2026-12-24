package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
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
// ever holds a complete copy; an existing one is kept and returned untouched, unless the database has
// events since: then it is the backup of an earlier upgrade that was rolled back, and is replaced.
func backup(ctx context.Context, db *sql.DB, dbPath string) (string, error) {
	dst := dbPath + ".pre-fold"
	if ok, err := backupCurrent(db, dst); ok || err != nil {
		return dst, err
	}
	if _, err := os.Stat(dst); err == nil {
		log.Printf("store: %s is from an earlier upgrade, replacing it with a new backup", dst)
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp) // left by an interrupted run
	createPrivate(tmp)
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("backup to %s: %w", dst, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("backup to %s: %w", dst, err)
	}
	return dst, nil
}

// backupCurrent reports whether the copy at path exists and has the newest event of db.
func backupCurrent(db *sql.DB, path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	b, err := sql.Open("sqlite", "file:"+url.PathEscape(path)+"?immutable=1")
	if err != nil {
		return false, err
	}
	defer b.Close()
	var have, want sql.NullInt64
	if err := b.QueryRow(`SELECT max(id) FROM events`).Scan(&have); err != nil {
		return false, fmt.Errorf("history fold paused: cannot read the backup at %s, move it away: %w", path, err)
	}
	if err := db.QueryRow(`SELECT max(id) FROM events`).Scan(&want); err != nil {
		return false, err
	}
	return have.Int64 >= want.Int64, nil
}

// EngageKey is the 32-byte key that seals visit tokens, created once per database. Once it exists, reading it needs
// no write lock, so a busy database cannot keep the server from having it.
func (s *Store) EngageKey() ([]byte, error) {
	k, ok, err := setting(s.db, "engage_key")
	if err != nil {
		return nil, err
	}
	if !ok {
		fresh := make([]byte, 32)
		_, _ = rand.Read(fresh) // never returns an error
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES('engage_key', ?)`, fresh); err != nil {
			return nil, fmt.Errorf("create the key for visit tokens: %w", err)
		}
		if k, _, err = setting(s.db, "engage_key"); err != nil {
			return nil, err
		}
	}
	if len(k) != 32 {
		return nil, fmt.Errorf("the key for visit tokens has %d bytes, not 32", len(k))
	}
	return []byte(k), nil
}

// foldTargetSQL picks the pageview an engage belongs to: the latest one of its session and
// path at or before it. When there is none, the server's clock may have been set back in between, and it is the
// first one up to 5 s after it. It runs through events_site_session_ts; the unary plus on type keeps the
// planner off events_site_type_ts, which would walk every pageview of the site before ts.
// foldStep does the same for stored rows.
const foldTargetSQL = `SELECT coalesce(
	(SELECT id FROM events WHERE site_id=?1 AND session_id=?2 AND +type='pageview' AND path=?3 AND ts<=?4
		ORDER BY ts DESC, id DESC LIMIT 1),
	(SELECT id FROM events WHERE site_id=?1 AND session_id=?2 AND +type='pageview' AND path=?3 AND ts>?4 AND ts<=?4+5000
		ORDER BY ts, id LIMIT 1))`

// foldUpdateSQL merges an engage into its pageview. dwell_ms is how long the page stayed
// active, and reports take a session's length from it: the time from the pageview to its last
// engage. An engage is sent however late the page is looked at again, so when more than the
// 30 idle minutes that end a session passed since the page was last active (ts+dwell_ms), not
// counting the time read since, the visitor was away: only the time read is added, never the
// hours a tab sat hidden. Every right-hand side reads the row as it was before the update.
// ?1 to ?4 are those of foldTargetSQL, ?4 the engage's ts; ?5 is the engaged time, ?6 the scroll depth.
const foldUpdateSQL = `UPDATE events SET engaged_ms=max(engaged_ms,?5), scroll_pct=max(scroll_pct,?6),
	dwell_ms=CASE WHEN ?4-ts-dwell_ms-max(?5-engaged_ms,0)>1800000
		THEN dwell_ms+max(?5-engaged_ms,0) ELSE max(dwell_ms,?4-ts) END
	WHERE id=(` + foldTargetSQL + `)`

// foldEngage merges e into its pageview row and reports whether one absorbed it. An engage with
// no session, or no matching pageview, is left for the caller to store as a row.
func foldEngage(upd *sql.Stmt, e Event) (bool, error) {
	// An agent's engage can upgrade how the session was verified, which only its own row carries.
	if e.SessionID == "" || e.Agent != "" {
		return false, nil
	}
	res, err := upd.Exec(e.SiteID, e.SessionID, e.Path, e.TS, e.EngagedMs, e.ScrollPct)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// earlyEngageSQL finds the engage events of a pageview that were stored before it: the pageview was tried again after a
// failure, or lost the race. They can be older than it by a visit's 30 idle minutes at most. It runs for every
// pageview, through events_engage_early, which holds only such rows: the conditions on type and agent must
// stay as that index has them, or the planner falls back to reading every row of the visit
// (TestEarlyEngageLookupSkipsTheVisit).
const earlyEngageSQL = `SELECT id, ts, engaged_ms, scroll_pct FROM events
	WHERE site_id=? AND session_id=? AND type='engage' AND agent='' AND path=? AND ts>=?-1800000`

// foldEarlier merges the engage events that were stored before their pageview pv into it, and deletes their rows.
func foldEarlier(tx *sql.Tx, early, upd *sql.Stmt, pv Event) error {
	if pv.SessionID == "" {
		return nil
	}
	rows, err := early.Query(pv.SiteID, pv.SessionID, pv.Path, pv.TS)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := map[int64]Event{}
	for rows.Next() {
		var id int64
		e := Event{SiteID: pv.SiteID, SessionID: pv.SessionID, Path: pv.Path}
		if err := rows.Scan(&id, &e.TS, &e.EngagedMs, &e.ScrollPct); err != nil {
			return err
		}
		e.TS = max(e.TS, pv.TS+int64(e.EngagedMs)) // the page was open for at least as long as it was read
		found[id] = e
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for id, e := range found {
		if ok, err := foldEngage(upd, e); err != nil {
			return err
		} else if !ok {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM events WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

// SetFold turns folding engage events into their pageview on (the default) or off.
func (s *Store) SetFold(on bool) { s.noFold.Store(!on) }
