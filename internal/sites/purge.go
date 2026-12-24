package sites

import (
	"fmt"
	"log"
	"time"

	"trail/internal/store"
)

// purgeTables hold per-site rows deleted by Remove with purge.
var purgeTables = []string{"events", "goals", "identity_map", "funnels", "notes", "shares", "api_tokens", "views", "crawl_hits", "crawl_batches"}

// purgeKey + site id is the settings key that marks a removed site whose data is being deleted. It is set in the
// transaction that removes the site and cleared by the last step, so a restart in between does not forget the rest.
const purgeKey = "purge:"

// purgeRows is about how many rows one transaction of a purge deletes. The transactions are short because every
// other write on the server (events, crawler reports, settings) waits for them, and gives up after 5 s.
const purgeRows = 1000

// purgeSteps delete the big tables of a site step by step. They run in order, each until it deletes nothing.
// Parameters: site id, rows. Nothing of a site that exists is deleted: a version without the mark, after a rollback,
// adds the site again, from TRAIL_SITES even by itself, and then its data is in use.
var purgeSteps = []string{
	`DELETE FROM events WHERE id IN (SELECT id FROM events WHERE site_id=?1 ORDER BY ts LIMIT ?2)` + purgeGone,
	`DELETE FROM identity_map WHERE rowid IN (SELECT rowid FROM identity_map WHERE site_id=?1 LIMIT ?2)` + purgeGone,
	// No rowid here: whole hours, up to the one that holds row number purgeRows.
	`DELETE FROM crawl_hits WHERE site_id=?1 AND hour<=coalesce(
		(SELECT hour FROM crawl_hits WHERE site_id=?1 ORDER BY hour LIMIT 1 OFFSET ?2), 9223372036854775807)` + purgeGone,
}

const purgeGone = ` AND NOT EXISTS (SELECT 1 FROM sites WHERE id=?1)`

// purgeWait is how long Remove waits for the data to go before it leaves the rest to the background. It is well
// under the HTTP server's 30 s for one answer. A variable for the tests.
var purgeWait = 10 * time.Second

// Remove deletes the site so ingest stops accepting it. With purge, its
// events, goals, identities, funnels, notes, share links, site-bound API
// tokens, saved views and crawler hits go too. They go in small steps, so that other writes
// get their turn; what a large site still has after purgeWait is deleted in the background.
// When the backup of an upgrade cannot be cleaned too, the site stays, to try again.
func (r *Registry) Remove(id string, purge bool) error {
	if _, ok := r.Get(id); ok && purge {
		if err := store.CheckBackup(r.bg, r.db); err != nil {
			return fmt.Errorf("remove site: %w", err)
		}
	}
	if err := r.remove(id, purge); err != nil {
		return err
	}
	r.rmu.Lock()
	delete(r.rej, id)
	delete(r.badSig, id)
	r.rmu.Unlock()
	if !purge {
		return nil
	}
	done := make(chan struct{})
	r.purges.Go(func() {
		defer close(done)
		r.purge(id)
	})
	select {
	case <-done:
	case <-time.After(purgeWait):
		log.Printf("sites: %s is removed, its data is being deleted in the background", id)
	}
	return nil
}

// remove deletes the row of the site and, with purge, notes that its data has to go.
func (r *Registry) remove(id string, purge bool) error {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("remove site: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	res, err := tx.Exec(`DELETE FROM sites WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("remove site: %w", err)
	}
	n, _ := res.RowsAffected()
	if n > 0 && purge {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO settings(key, value) VALUES(?, '1')`, purgeKey+id); err != nil {
			return fmt.Errorf("remove site: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("remove site: %w", err)
	}
	if err := r.load(); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ResumePurges deletes, in the background, the data that a stopped server left of removed sites. then is called
// once it is all gone.
func (r *Registry) ResumePurges(then func()) error {
	rows, err := r.db.Query(`SELECT substr(key, ?) FROM settings WHERE key>? AND key<?`, len(purgeKey)+1, purgeKey, purgeKey+"~")
	if err != nil {
		return fmt.Errorf("resume purges: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("resume purges: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("resume purges: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	r.purges.Go(func() {
		for _, id := range ids {
			if _, back := r.cached(id); !back {
				log.Printf("sites: deleting the rest of the data of the removed site %s", id)
			}
			r.purge(id)
		}
		if r.bg.Err() == nil && then != nil {
			then()
		}
	})
	return nil
}

// purge deletes all rows of the removed site id. After a failed step it tries again, until Close.
func (r *Registry) purge(id string) {
	var wait time.Duration
	for step := 0; step <= len(purgeSteps)+1; {
		start := time.Now()
		more, err := r.purgeStep(id, step)
		if err != nil {
			if r.bg.Err() != nil {
				return
			}
			wait = min(max(2*wait, time.Second), 30*time.Second)
			log.Printf("sites: delete the data of %s, trying again in %v: %v", id, wait, err)
		} else {
			// As long a break as the step took, so that waiting writers get in.
			wait = max(time.Since(start), 5*time.Millisecond)
			if !more {
				step++
				wait = 0
			}
		}
		select {
		case <-r.bg.Done():
			return
		case <-time.After(wait):
		}
	}
	if err := store.EmptyWAL(r.bg, r.db); err != nil && r.bg.Err() == nil {
		log.Printf("sites: %v", err)
	}
}

// purgeStep runs step number i once and reports whether it must run again. The step after the last of purgeSteps
// cleans the backup of an upgrade. The one after that deletes the small tables, whatever is left in the big ones,
// and the mark, together.
func (r *Registry) purgeStep(id string, i int) (more bool, err error) {
	if i < len(purgeSteps) {
		res, err := r.db.ExecContext(r.bg, purgeSteps[i], id, purgeRows)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		return n > 0, err
	}
	if i == len(purgeSteps) {
		var back bool
		if err := r.db.QueryRowContext(r.bg, `SELECT EXISTS(SELECT 1 FROM sites WHERE id=?)`, id).Scan(&back); err != nil || back {
			return false, err
		}
		return false, store.PurgeBackup(r.bg, r.db, purgeTables, id)
	}
	tx, err := r.db.BeginTx(r.bg, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	if _, err := tx.Exec(`DELETE FROM settings WHERE key=?`, purgeKey+id); err != nil {
		return false, err
	}
	for _, table := range purgeTables {
		// security: table names are the fixed list above, never input.
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE site_id=?1`+purgeGone, id); err != nil {
			return false, fmt.Errorf("purge %s: %w", table, err)
		}
	}
	return false, tx.Commit()
}
