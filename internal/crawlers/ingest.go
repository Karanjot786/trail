package crawlers

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"trail/internal/enrich"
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
// fragment and is capped at 512 bytes. A record whose time is before 2000 or in the future is left out. It returns
// how many records were kept.
func Ingest(db *sql.DB, site string, recs []Record, verify Verify) (int, error) {
	kept, _, err := IngestBatch(db, site, Batch{}, recs, verify)
	return kept, err
}

// Batch says which records of a sender's batch a request holds: those from number From on. A batch may arrive in
// several requests, in order. An empty ID is no batch.
type Batch struct {
	ID   string
	From int
}

// batchDays is how long a batch is remembered: long enough to run a failed import again.
const batchDays = 7

// IngestBatch is Ingest for records of a batch. It leaves out the first of recs that the site has already sent as
// part of the same batch, and returns how many those were. So a sender that did not hear the answer can send them
// again, also divided over the requests in another way.
func IngestBatch(db *sql.DB, site string, b Batch, recs []Record, verify Verify) (kept, repeats int, err error) {
	hits, kept := aggregate(recs, verify)
	if len(recs) == 0 || len(hits) == 0 && b.ID == "" {
		return 0, 0, nil
	}
	ingestMu.Lock()
	defer ingestMu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		return 0, 0, fmt.Errorf("ingest crawls: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if b.ID != "" {
		if repeats, err = progress(tx, site, b, recs); err != nil {
			return 0, 0, fmt.Errorf("ingest crawls: %w", err)
		}
		if repeats > 0 {
			hits, kept = aggregate(recs[repeats:], verify)
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, verified, n, checked, last_ts) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(site_id, hour, bot, path, status, verified) DO UPDATE SET n=n+excluded.n, checked=checked+excluded.checked, last_ts=max(last_ts, excluded.last_ts)`)
	if err != nil {
		return 0, 0, fmt.Errorf("ingest crawls: %w", err)
	}
	defer stmt.Close()
	for k, h := range hits {
		if _, err := stmt.Exec(site, k.hour, k.bot, k.path, k.status, k.verified, h.n, h.checked, h.last); err != nil {
			return 0, 0, fmt.Errorf("ingest crawls: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("ingest crawls: %w", err)
	}
	return kept, repeats, nil
}

// firstTS is 2000-01-01 in unix ms: an earlier time is not in milliseconds.
const firstTS = 946_684_800_000

// soonTS is the newest time a request can have: an hour from now, for clocks that differ. One from the far
// future would stay in every report, and used to make --since auto skip the real lines.
func soonTS() int64 { return time.Now().Add(time.Hour).UnixMilli() }

func aggregate(recs []Record, verify Verify) (hits map[hitKey]*hit, kept int) {
	hits = map[hitKey]*hit{}
	soon := soonTS()
	for _, r := range recs {
		name, _, _, ok := Lookup(r.UA)
		known := r.Status == 0 || (r.Status >= 100 && r.Status <= 599)
		if !ok || r.TS < firstTS || r.TS > soon || !known {
			continue
		}
		verified, checked := false, false
		if verify != nil && r.IP != "" {
			verified, checked = verify(name, r.IP)
		}
		k := hitKey{hour: r.TS - r.TS%3_600_000, bot: name, path: cleanPath(r.Path), status: r.Status / 100, verified: verified}
		h := hits[k]
		if h == nil {
			h = &hit{}
			hits[k] = h
		}
		h.n++
		if checked {
			h.checked++
		}
		h.last = max(h.last, r.TS)
		kept++
	}
	return hits, kept
}

// progress records that b now goes up to the end of recs, and returns how many of recs were stored before.
//
// Two logs that start with the same record have the same b.ID. The digest covers all that is stored of b, so it tells
// them apart only when a request holds the batch from its start and at least that many records. A shorter request,
// as a live log sends, counts as a repeat. A digest of each record would find that out too, but takes 20 KB or more
// per batch, for a case that needs the same bot, address, path, status and second at the start of two logs.
func progress(tx *sql.Tx, site string, b Batch, recs []Record) (repeats int, err error) {
	now := time.Now()
	if _, err := tx.Exec(`DELETE FROM crawl_batches WHERE ts<?`, now.AddDate(0, 0, -batchDays).UnixMilli()); err != nil {
		return 0, err
	}
	n, sum := 0, []byte(nil)
	err = tx.QueryRow(`SELECT n, sum FROM crawl_batches WHERE site_id=? AND id=?`, site, b.ID).Scan(&n, &sum)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	repeats = min(max(n-b.From, 0), len(recs))
	if b.From == 0 && n <= len(recs) && !bytes.Equal(digest(nil, recs[:n]), sum) {
		n, sum, repeats = 0, nil, 0 // another log that starts with the same record
	}
	if end := b.From + len(recs); end > n {
		n, sum = end, digest(sum, recs[repeats:])
	}
	_, err = tx.Exec(`INSERT INTO crawl_batches(site_id, id, ts, n, sum) VALUES(?,?,?,?,?)
		ON CONFLICT(site_id, id) DO UPDATE SET ts=excluded.ts, n=excluded.n, sum=excluded.sum`, site, b.ID, now.UnixMilli(), n, sum)
	return repeats, err
}

// digest extends sum, the digest of the records before recs, over recs.
func digest(sum []byte, recs []Record) []byte {
	h := sha256.New()
	for _, r := range recs {
		h.Reset()
		h.Write(sum)
		_ = json.NewEncoder(h).Encode(r) // a Record always encodes, and a hash takes every write
		sum = h.Sum(nil)
	}
	return sum
}

// LastTS is the newest stored crawl request for site (unix ms), 0 when none.
// `trail crawlers import --since auto` skips records at or before it. Rows from the future, which older versions
// stored, do not count: they would make it skip every real line.
func LastTS(db *sql.DB, site string) (int64, error) {
	var ts sql.NullInt64
	if err := db.QueryRow(`SELECT max(last_ts) FROM crawl_hits WHERE site_id=? AND hour<=?`, site, soonTS()).Scan(&ts); err != nil {
		return 0, fmt.Errorf("last crawl: %w", err)
	}
	return ts.Int64, nil
}

func cleanPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if i := strings.Index(p, "://"); i > 0 && !strings.Contains(p[:i], "/") { // absolute-form request target, not /web/https://…
		if j := strings.IndexByte(p[i+3:], '/'); j >= 0 {
			p = p[i+3+j:]
		} else {
			p = "/"
		}
	}
	p = enrich.Mask(enrich.DecodePath(p)) // crawlers differ in what they encode; masked as a page view's path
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
