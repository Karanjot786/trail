package crawlers

import (
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// maxPath caps a stored path (bytes, cut on a rune boundary).
const maxPath = 512

type hitKey struct {
	hour     int64
	bot      string
	path     string
	status   int
	verified bool
}

type hit struct{ n, checked, last int64 }

// Verify compares a crawler's address with its operator's published IP list. checked is false when there is no such
// list, or none is loaded: then nobody knows, which is not the same as an address outside the list.
type Verify func(bot, ip string) (verified, checked bool)

// ingestMu queues the writes of a burst of reports here, where they wait without a database connection each.
var ingestMu sync.Mutex

// Ingest stores the records whose user agent is in the catalogue for site,
// adding to crawl_hits per hour x bot x path x status class (1 to 5, or 0 when
// the status is unknown) x verified, and counting the requests verify could
// check. A record without an IP, and every record when verify is nil, is
// neither verified nor checked. The path loses its query and
// fragment and is capped at 512 bytes. It returns how many records were kept.
func Ingest(db *sql.DB, site string, recs []Record, verify Verify) (int, error) {
	kept, _, err := IngestBatch(db, site, "", recs, verify)
	return kept, err
}

// batchDays is how long a batch id is remembered: long enough to run a failed import again.
const batchDays = 7

// IngestBatch is Ingest for a batch with an id ("" = none). A batch whose id the site has already sent stores
// nothing and reports repeat, so a sender that did not hear the answer can send it again.
func IngestBatch(db *sql.DB, site, id string, recs []Record, verify Verify) (n int, repeat bool, err error) {
	agg := map[hitKey]*hit{}
	kept := 0
	for _, r := range recs {
		name, _, _, ok := Lookup(r.UA)
		known := r.Status == 0 || (r.Status >= 100 && r.Status <= 599)
		if !ok || r.TS <= 0 || !known {
			continue
		}
		verified, checked := false, false
		if verify != nil && r.IP != "" {
			verified, checked = verify(name, r.IP)
		}
		k := hitKey{hour: r.TS - r.TS%3_600_000, bot: name, path: cleanPath(r.Path), status: r.Status / 100, verified: verified}
		h := agg[k]
		if h == nil {
			h = &hit{}
			agg[k] = h
		}
		h.n++
		if checked {
			h.checked++
		}
		h.last = max(h.last, r.TS)
		kept++
	}
	if len(agg) == 0 {
		return 0, false, nil
	}
	ingestMu.Lock()
	defer ingestMu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		return 0, false, fmt.Errorf("ingest crawls: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if id != "" {
		now := time.Now()
		if _, err := tx.Exec(`DELETE FROM crawl_batches WHERE ts<?`, now.AddDate(0, 0, -batchDays).UnixMilli()); err != nil {
			return 0, false, fmt.Errorf("ingest crawls: %w", err)
		}
		res, err := tx.Exec(`INSERT OR IGNORE INTO crawl_batches(site_id, id, ts) VALUES(?,?,?)`, site, id, now.UnixMilli())
		if err != nil {
			return 0, false, fmt.Errorf("ingest crawls: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return 0, err == nil, err
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, verified, n, checked, last_ts) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(site_id, hour, bot, path, status, verified) DO UPDATE SET n=n+excluded.n, checked=checked+excluded.checked, last_ts=max(last_ts, excluded.last_ts)`)
	if err != nil {
		return 0, false, fmt.Errorf("ingest crawls: %w", err)
	}
	defer stmt.Close()
	for k, h := range agg {
		if _, err := stmt.Exec(site, k.hour, k.bot, k.path, k.status, k.verified, h.n, h.checked, h.last); err != nil {
			return 0, false, fmt.Errorf("ingest crawls: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("ingest crawls: %w", err)
	}
	return kept, false, nil
}

// LastTS is the newest stored crawl request for site (unix ms), 0 when none.
// `trail crawlers import --since auto` skips records at or before it. Rows from the future, which a wrong clock or
// time format left behind, do not count: they would make it skip every real line.
func LastTS(db *sql.DB, site string) (int64, error) {
	var ts sql.NullInt64
	soon := time.Now().Add(time.Hour).UnixMilli()
	if err := db.QueryRow(`SELECT max(last_ts) FROM crawl_hits WHERE site_id=? AND hour<=?`, site, soon).Scan(&ts); err != nil {
		return 0, fmt.Errorf("last crawl: %w", err)
	}
	return ts.Int64, nil
}

func cleanPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if i := strings.Index(p, "://"); i >= 0 { // absolute-form request target
		if j := strings.IndexByte(p[i+3:], '/'); j >= 0 {
			p = p[i+3+j:]
		} else {
			p = "/"
		}
	}
	if len(p) > maxPath {
		p = p[:maxPath]
		for !utf8.ValidString(p) {
			p = p[:len(p)-1]
		}
	}
	if p == "" {
		p = "/"
	}
	return p
}
