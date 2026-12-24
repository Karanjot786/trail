// Package store persists events to SQLite through a batched, non-blocking writer.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed schema.sql
var schema string

const (
	queueCap   = 10000
	batchSize  = 500
	flushEvery = time.Second
)

// Event is one tracked event. Props is a JSON object string.
type Event struct {
	SiteID, Type, AnonID, SessionID, UserID, Host, Path, Route string
	UTMSource, UTMMedium, UTMCampaign, UTMTerm, UTMContent     string
	RefHost, RefURL, Name, Props, Country, Region, City        string
	Device, Browser, OS, Env                                   string
	TS                                                         int64
	EngagedMs, ScrollPct                                       int
	IsBot                                                      bool
	Retry                                                      int    // how many times the tracker resent this event
	Agent                                                      string // AI agent id ("" = not an agent); IsBot is set too
	AgentVia                                                   string // how the agent was recognised: "" | ua | ip | relay | sig
	GeoSrc                                                     string // which source answered geo: "" (database) | vercel | cloudflare | netlify
	// LinkAnon and LinkSession name a private visit (its server-side ids) that this event's
	// visitor has just upgraded from, by consent or identify. Not stored: the writer moves that
	// visit's rows to this event's AnonID and SessionID first, so one person stays one visitor.
	LinkAnon, LinkSession string
	// LinkBefore names earlier sessions of that visit, which a new landing source ended (a
	// return from a login provider or a hosted checkout). Not stored: their rows move to this
	// event's AnonID too and keep their session id, as the sessions of a full-mode visitor do.
	LinkBefore []string
	// FoldSession is where the pageviews of this engage's private visit went when the visit
	// was joined. Not stored: an engage with no pageview to fold into in its own session
	// tries that one, so the time on a page that was open during the join follows the page.
	// The engage's own session can be empty: then only FoldSession is tried.
	FoldSession string
	First       bool  // ingest knows that no copy of it came before, so the writer does not look for one
	request     int64 // which EnqueueBatch call queued the event, set there; see resent
}

// Store owns the database and the in-memory write queue.
type Store struct {
	db                      *sql.DB
	path                    string
	queue                   chan Event
	kick                    chan struct{}
	mu                      sync.Mutex // serialises Flush and guards closed
	qmu                     sync.Mutex // serialises producers so a batch is admitted whole
	requests                int64      // EnqueueBatch calls so far; guarded by qmu
	closed                  bool
	closing                 bool               // Close has begun: refuse new events; guarded by qmu
	stopWriter              context.CancelFunc // stops the writer goroutine (nil until Start)
	wwg                     sync.WaitGroup     // joins that goroutine at Close
	failingSince            time.Time          // first failure of the current run of failed writes; guarded by mu
	failingFor              atomic.Int64       // see FailingFor
	dropped                 atomic.Int64
	failed                  atomic.Int64
	pending                 []Event        // drained from the queue, not yet committed; guarded by mu
	pendCap                 int            // most events pending may hold (queueCap; tests lower it)
	every                   time.Duration  // the timer flush interval (flushEvery; tests raise it)
	foldReady, foldFinished bool           // history fold state; only the writer goroutine touches it, down to walNext
	foldWait                time.Duration  // the pause after the last failure
	foldNext                time.Time      // no fold work before this
	foldSaid                string         // the failure logged last
	walNext                 time.Time      // see trimWAL
	backupErr               error          // of the pre-fold backup; read only while backingUp is false
	backedUp                atomic.Bool    // the pre-fold backup is written
	backingUp               atomic.Bool    // the pre-fold backup goroutine is running
	bwg                     sync.WaitGroup // joins that goroutine at Close
	noFold                  atomic.Bool    // true: engage events are stored as rows (tests write unfolded history)
	knownOnly               atomic.Bool    // see KnownSitesOnly
	bg                      context.Context
	stopBg                  context.CancelFunc // ends the long background statements at Close
}

// writeLockSQL takes the write lock and changes nothing.
const writeLockSQL = `DELETE FROM settings WHERE key=''`

// Open opens (or creates) the database at path, enabling WAL and a 5 s busy timeout.
func Open(path string) (*Store, error) {
	createPrivate(path)
	dsn := "file:" + url.PathEscape(path) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=journal_size_limit(" + strconv.Itoa(walKeep) + ")" +
		// Deleted rows are overwritten, not only marked free: a deleted website or person is gone from the file.
		"&_pragma=secure_delete(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, openError(path, fmt.Errorf("apply schema: %w", err))
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, openError(path, err)
	}
	// On a database that is up to date nothing was written until here. Without this, a server that may only read
	// the file starts, looks healthy and stores nothing.
	if _, err := db.Exec(writeLockSQL); isUnwritable(err) {
		_ = db.Close()
		return nil, openError(path, err)
	}
	bg, stop := context.WithCancel(context.Background())
	return &Store{
		bg:      bg,
		stopBg:  stop,
		db:      db,
		path:    path,
		queue:   make(chan Event, queueCap),
		kick:    make(chan struct{}, 1),
		every:   flushEvery,
		pendCap: queueCap,
	}, nil
}

// createPrivate creates the file at path, if there is none, readable by its owner only: it is
// going to hold visitors' data and the key that signs logins. SQLite gives the -wal and -shm
// files the same mode. An existing file keeps its mode, which may be there for a backup job. On
// an error SQLite tries to create the file and says what is wrong.
func createPrivate(path string) {
	if path == ":memory:" {
		return
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
		_ = f.Close()
	}
}

// migrate adds columns that databases created by older versions lack, and drops indexes that
// newer ones make redundant.
func migrate(db *sql.DB) error {
	// events_site_session_ts(site_id, session_id, ts) serves every lookup the older
	// events_site_session(site_id, session_id) did (perf gate in internal/query/perf_test.go).
	if _, err := db.Exec(`DROP INDEX IF EXISTS events_site_session`); err != nil {
		return fmt.Errorf("drop events_site_session: %w", err)
	}
	cols := []struct{ name, def string }{
		{"retry", "retry INTEGER NOT NULL DEFAULT 0"},
		{"agent", "agent TEXT NOT NULL DEFAULT ''"},
		{"agent_via", "agent_via TEXT NOT NULL DEFAULT ''"},
		{"geo_src", "geo_src TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range cols {
		ok, err := hasColumn(db, "events", c.name)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if err := addColumn(db, "events", c.name, c.def); err != nil {
			return err
		}
	}
	// After the ALTERs: on old databases schema.sql runs before the agent column exists.
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS events_site_agent_ts ON events(site_id, ts) WHERE agent<>''`); err != nil {
		return fmt.Errorf("create events_site_agent_ts: %w", err)
	}
	if err := migrateCrawlHits(db); err != nil {
		return err
	}
	// Rows from before this column stay at 0: their verified=0 may mean "not in the list" or "never checked".
	if ok, err := hasColumn(db, "crawl_hits", "checked"); err != nil {
		return err
	} else if !ok {
		if err := addColumn(db, "crawl_hits", "checked", "checked INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	return migrateVersioned(db)
}

// Versioned migration steps: each step's number is the user_version it leaves behind.
const (
	verDwell    = 1 // events.dwell_ms
	verIndexes  = 2 // trimmed index set
	verEndIdx   = 3 // events_site_end, for the live reports' fold lookback
	verTypeIdx  = 4 // events_site_type_ts, for the (site, type) scans the partial name index cannot serve
	verEarlyIdx = 5 // events_engage_early, for the time on page that was stored before its pageview
	// schemaVersion is the PRAGMA user_version this binary migrates to: the newest step.
	schemaVersion = verEarlyIdx
)

// trimmedIndexes are the v1 index names the v2 step drops. A downgraded binary recreates them.
var trimmedIndexes = []string{"events_site_type_name_ts", "events_site_user_ts"}

// addColumn adds a column. "duplicate column name" means another opener added it first: success.
func addColumn(db *sql.DB, table, name, def string) error {
	if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + def); err != nil {
		if strings.Contains(err.Error(), "duplicate column name") {
			return nil
		}
		return fmt.Errorf("add %s column: %w", name, err)
	}
	return nil
}

// migrateVersioned runs the numbered steps above PRAGMA user_version. Each step is idempotent.
func migrateVersioned(db *sql.DB) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}
	// done records a finished step; user_version only ever moves up.
	done := func(step int) error {
		if v >= step {
			return nil
		}
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, step)); err != nil {
			return fmt.Errorf("set user_version: %w", err)
		}
		v = step
		return nil
	}
	if v < verDwell {
		// Constant default: SQLite rewrites no rows, so this is instant on any size of database.
		ok, err := hasColumn(db, "events", "dwell_ms")
		if err != nil {
			return err
		}
		if !ok {
			if err := addColumn(db, "events", "dwell_ms", "dwell_ms INTEGER NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
		if err := done(verDwell); err != nil {
			return err
		}
	}
	// Also when user_version is already 2: a downgraded binary recreates the old indexes without
	// touching it.
	old, err := hasIndex(db, trimmedIndexes...)
	if err != nil {
		return err
	}
	if v < verIndexes || old {
		// New names, not reused ones, so a downgraded binary recreates its own full indexes. Create
		// before drop. Runs at Open, before ingest listens, so the index build blocks no writer.
		qs := []string{`CREATE INDEX IF NOT EXISTS events_site_name_ts ON events(site_id, type, name, ts) WHERE name<>''`}
		for _, n := range trimmedIndexes {
			qs = append(qs, `DROP INDEX IF EXISTS `+n)
		}
		for _, q := range qs {
			if _, err := db.Exec(q); err != nil {
				return fmt.Errorf("migrate to v2: %w", err)
			}
		}
		if err := done(verIndexes); err != nil {
			return err
		}
	}
	if v < verEndIdx {
		// Where a folded pageview's dwell ends. The live reports ask for the pageviews still in dwell
		// at the start of their window; this index answers that with a range seek, not a day scan.
		// ts is the third column so a query can drop rows by ts without reading the table. The expression
		// must match query.activeEnd.
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS events_site_end ON events(site_id, (ts+dwell_ms), ts) WHERE dwell_ms>0`); err != nil {
			return fmt.Errorf("migrate to v3: %w", err)
		}
		if err := done(verEndIdx); err != nil {
			return err
		}
	}
	if v < verTypeIdx {
		// events_site_name_ts is partial (name<>''), so a lookup by type alone (event catalogue, the
		// outbound filter, the event breakdown) cannot use it and would scan events_site_ts over the
		// window. This index restores the seek. It is partial (non-pageview rows are a small share after the
		// fold), and the three reports' WHERE carry a literal type<>'pageview' so the planner can use it.
		// It is additive, so a downgrade is unaffected.
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS events_site_type_ts ON events(site_id, type, ts) WHERE type<>'pageview'`); err != nil {
			return fmt.Errorf("migrate to v4: %w", err)
		}
		if err := done(verTypeIdx); err != nil {
			return err
		}
	}
	if v < verEarlyIdx {
		// The writer asks at every pageview for the time on page that was stored before it (earlyEngageSQL).
		// Through events_site_session_ts that read every row of the visit, so a long visit cost more with each
		// pageview. This index holds only the engage rows that are still rows (after the fold: those without
		// a pageview), by visit and page, so the question costs the same however long the visit is. The WHERE
		// must match earlyEngageSQL. It is additive, so a downgrade is unaffected.
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS events_engage_early ON events(site_id, session_id, path, ts)
			WHERE type='engage' AND agent=''`); err != nil {
			return fmt.Errorf("migrate to v5: %w", err)
		}
		if err := done(verEarlyIdx); err != nil {
			return err
		}
	}
	return nil
}

// hasIndex reports whether any of the named indexes exists.
func hasIndex(db *sql.DB, names ...string) (bool, error) {
	for _, n := range names {
		var c int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name=?`, n).Scan(&c); err != nil {
			return false, fmt.Errorf("inspect index %s: %w", n, err)
		}
		if c > 0 {
			return true, nil
		}
	}
	return false, nil
}

// hasColumn reports whether table has the named column.
func hasColumn(db *sql.DB, table, name string) (bool, error) {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, name).Scan(&n); err != nil {
		return false, fmt.Errorf("inspect %s: %w", table, err)
	}
	return n > 0, nil
}

// migrateCrawlHits rebuilds a crawl_hits table that predates the verified key column.
func migrateCrawlHits(db *sql.DB) error {
	ok, err := hasColumn(db, "crawl_hits", "verified")
	if err != nil || ok {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin crawl_hits rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	stmts := []string{
		`CREATE TABLE crawl_hits_v2(site_id TEXT NOT NULL, hour INTEGER NOT NULL, bot TEXT NOT NULL, path TEXT NOT NULL,
			status INTEGER NOT NULL, verified INTEGER NOT NULL DEFAULT 0, n INTEGER NOT NULL, last_ts INTEGER NOT NULL,
			PRIMARY KEY(site_id, hour, bot, path, status, verified)) WITHOUT ROWID`,
		`INSERT INTO crawl_hits_v2(site_id, hour, bot, path, status, verified, n, last_ts)
			SELECT site_id, hour, bot, path, status, 0, n, last_ts FROM crawl_hits`,
		`DROP TABLE crawl_hits`,
		`ALTER TABLE crawl_hits_v2 RENAME TO crawl_hits`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("rebuild crawl_hits: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit crawl_hits rebuild: %w", err)
	}
	return nil
}

// DB exposes the underlying database for read queries.
func (s *Store) DB() *sql.DB { return s.db }

// KnownSitesOnly makes the writer leave out events of sites that are not in the sites table. Ingest checks the site
// when a request arrives, but its events are written up to a second later, and a site can be deleted in between:
// they would stay behind for good, and come back with a new site of the same id.
func (s *Store) KnownSitesOnly() { s.knownOnly.Store(true) }

// Dropped reports how many events were refused because the queue was full or the store was closing.
func (s *Store) Dropped() int64 { return s.dropped.Load() }

// Enqueue queues e for the next flush. It never blocks: a full queue or a closing
// store refuses the event and reports false.
func (s *Store) Enqueue(e Event) bool { return s.EnqueueBatch([]Event{e}) }

// EnqueueBatch queues all of evs or none. It never blocks. On refusal it counts
// len(evs) as dropped and returns false, so the caller can tell the client to retry
// without a half-stored batch being duplicated.
func (s *Store) EnqueueBatch(evs []Event) bool {
	s.qmu.Lock()
	// Only Flush receives from the queue, so free space can only grow while qmu is held.
	if s.closing || cap(s.queue)-len(s.queue) < len(evs) {
		s.qmu.Unlock()
		s.dropped.Add(int64(len(evs)))
		return false
	}
	s.requests++
	for _, e := range evs {
		e.request = s.requests
		s.queue <- e
	}
	full := len(s.queue) >= batchSize
	s.qmu.Unlock()
	if full {
		select {
		case s.kick <- struct{}{}:
		default:
		}
	}
	return true
}

// Pending reports how many events wait for a write retry.
func (s *Store) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

// FailingFor reports how long event writes have kept failing: the time between the first and the
// latest failure since a write last worked. It is 0 while writes work and after a single failure.
func (s *Store) FailingFor() time.Duration { return time.Duration(s.failingFor.Load()) }

// Failed reports events dropped because SQLite rejected the row itself.
func (s *Store) Failed() int64 { return s.failed.Load() }

// retryable is false only for data errors, which a retry can never fix. Anything else
// (busy, locked, disk full, I/O, unknown) keeps the data: losing it silently is worse.
func retryable(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return true
	}
	switch se.Code() & 0xff {
	case sqlite3.SQLITE_CONSTRAINT, sqlite3.SQLITE_MISMATCH, sqlite3.SQLITE_TOOBIG, sqlite3.SQLITE_RANGE:
		return false
	}
	return true
}

// nextBackoff is 1 s after the first failure, doubling up to 30 s.
func nextBackoff(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Second
	}
	return min(d*2, 30*time.Second)
}

// logFailureEvery is how often a write outage that goes on is logged again.
const logFailureEvery = 5 * time.Minute

// Start runs the background writer: it flushes every second, or as soon as
// 500 events are waiting, until ctx is cancelled or the store is closed. After a
// failed write it backs off (1 s doubling to 30 s) and keeps the batch for retry.
func (s *Store) Start(ctx context.Context) {
	ctx, s.stopWriter = context.WithCancel(ctx)
	s.wwg.Go(func() {
		t := time.NewTicker(s.every)
		defer t.Stop()
		var backoff time.Duration
		var logged time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-s.kick:
			}
			err := s.Flush()
			if err == nil {
				if backoff > 0 {
					log.Printf("store: write recovered")
					backoff = 0
				}
				s.trimWAL()
				s.foldTick()
				continue
			}
			if backoff == 0 || time.Since(logged) >= logFailureEvery {
				logged = time.Now()
				log.Printf("store: flush failed, keeping %d events for retry (%d refused since start): %v", s.Pending()+len(s.queue), s.Dropped(), err)
			}
			backoff = nextBackoff(backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
		}
	})
}

// Flush writes the queued events, plus any batch a failed write left pending, in one
// transaction. A retryable failure keeps the batch pending and returns the error. A
// data error falls back to one transaction per event and drops only the rows SQLite rejects.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return s.flush()
}

// flush is Flush for a caller that holds mu.
func (s *Store) flush() error {
	s.qmu.Lock() // not while EnqueueBatch is halfway: the events of one request go into one write, see resent
	n := len(s.queue)
	s.qmu.Unlock()
	for ; n > 0 && len(s.pending) < s.pendCap; n-- {
		s.pending = append(s.pending, <-s.queue)
	}
	if len(s.pending) == 0 {
		return nil
	}
	err := s.write(s.pending)
	if err == nil {
		s.pending = nil
	} else if !retryable(err) {
		err = s.salvage()
	}
	switch {
	case err == nil:
		s.failingSince = time.Time{}
		s.failingFor.Store(0)
	case s.failingSince.IsZero():
		s.failingSince = time.Now()
	default:
		s.failingFor.Store(int64(time.Since(s.failingSince)))
	}
	return err
}

// salvage writes pending events one by one after a data error.
func (s *Store) salvage() error {
	var keep []Event
	var keepErr error
	var dropped int
	var lastBad error
	for _, e := range s.pending {
		err := s.write([]Event{e})
		switch {
		case err == nil:
		case retryable(err):
			keep, keepErr = append(keep, e), err
		default:
			dropped++
			lastBad = err
		}
	}
	s.pending = keep
	if dropped > 0 {
		s.failed.Add(int64(dropped))
		log.Printf("store: dropped %d unwritable events: %v", dropped, lastBad)
	}
	return keepErr
}

// linkVisitSQL moves the rows of one private visit to the ids its visitor now sends. It runs
// through events_site_session_ts; a visit is one session, so it touches a handful of rows, and
// none when the visit was moved before.
const linkVisitSQL = `UPDATE events SET anon_id=?, session_id=? WHERE site_id=? AND session_id=? AND anon_id=?`

func (s *Store) write(batch []Event) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit

	ins, err := tx.Prepare(`INSERT INTO events (site_id, ts, type, anon_id, session_id, user_id,
		host, path, route, utm_source, utm_medium, utm_campaign, utm_term, utm_content,
		referrer_host, referrer_url, name, props, engaged_ms, scroll_pct,
		country, region, city, device, browser, os, is_bot, env, retry, agent, agent_via, geo_src)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("prepare insert: %w", err)
	}
	defer ins.Close()
	idm, err := tx.Prepare(`INSERT OR IGNORE INTO identity_map (site_id, anon_id, user_id, ts) VALUES (?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("prepare identity: %w", err)
	}
	defer idm.Close()
	var fold, early *sql.Stmt
	if !s.noFold.Load() {
		if fold, err = tx.Prepare(foldUpdateSQL); err != nil {
			return fmt.Errorf("prepare fold: %w", err)
		}
		defer fold.Close()
		if early, err = tx.Prepare(earlyEngageSQL); err != nil {
			return fmt.Errorf("prepare fold: %w", err)
		}
		defer early.Close()
	}

	// The marks are read before anything is written. Take the write lock first: a transaction that starts with a
	// read fails at its first write when another writer has committed in between.
	if _, err := tx.Exec(writeLockSQL); err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	marks := agentMarks{}
	sent := resent{tx: tx}
	defer sent.close()
	gone := map[string]bool{} // sites of this batch: true when deleted
	for _, e := range batch {
		if s.knownOnly.Load() {
			if _, seen := gone[e.SiteID]; !seen {
				var known bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sites WHERE id=?)`, e.SiteID).Scan(&known); err != nil {
					return fmt.Errorf("find site: %w", err)
				}
				gone[e.SiteID] = !known
			}
			if gone[e.SiteID] {
				continue
			}
		}
		if e.LinkSession != "" && e.SessionID != "" && e.AnonID != "" {
			if _, err := tx.Exec(linkVisitSQL, e.AnonID, e.SessionID, e.SiteID, e.LinkSession, e.LinkAnon); err != nil {
				return fmt.Errorf("link visit: %w", err)
			}
			for _, id := range e.LinkBefore {
				if _, err := tx.Exec(linkVisitSQL, e.AnonID, id, e.SiteID, id, e.LinkAnon); err != nil {
					return fmt.Errorf("link visit: %w", err)
				}
			}
			if err := marks.joined(tx, &e); err != nil {
				return fmt.Errorf("agent session: %w", err)
			}
		}
		if err := marks.apply(tx, &e); err != nil {
			return fmt.Errorf("agent session: %w", err)
		}
		if fold != nil && e.Type == "engage" {
			ok, err := foldEngage(fold, e)
			if err == nil && !ok && e.FoldSession != "" {
				moved := e
				moved.SessionID = e.FoldSession
				ok, err = foldEngage(fold, moved)
			}
			if err != nil {
				return fmt.Errorf("fold engage: %w", err)
			} else if ok {
				continue
			}
		}
		if e.Retry > 0 && !e.First && e.Type != "engage" { // time on page adds up to the same however often it comes
			if again, err := sent.storedBefore(&e); err != nil {
				return fmt.Errorf("find resent event: %w", err)
			} else if again {
				continue
			}
		}
		res, err := ins.Exec(e.SiteID, e.TS, e.Type, e.AnonID, e.SessionID, e.UserID,
			e.Host, e.Path, e.Route, e.UTMSource, e.UTMMedium, e.UTMCampaign, e.UTMTerm, e.UTMContent,
			e.RefHost, e.RefURL, e.Name, e.Props, e.EngagedMs, e.ScrollPct,
			e.Country, e.Region, e.City, e.Device, e.Browser, e.OS, e.IsBot, e.Env, e.Retry, e.Agent, e.AgentVia, e.GeoSrc)
		if err != nil {
			return fmt.Errorf("insert event: %w", err)
		}
		if e.Retry > 0 {
			id, err := res.LastInsertId()
			if err != nil {
				return fmt.Errorf("insert event: %w", err)
			}
			sent.take(id, &e)
		}
		if fold != nil && e.Type == "pageview" {
			if err := foldEarlier(tx, early, fold, e); err != nil {
				return fmt.Errorf("fold earlier engage: %w", err)
			}
		}
		if e.Type == "identify" && e.UserID != "" && e.AnonID != "" {
			if _, err := idm.Exec(e.SiteID, e.AnonID, e.UserID, e.TS); err != nil {
				return fmt.Errorf("insert identity: %w", err)
			}
		}
	}
	return tx.Commit()
}

// Close stops the writer, writes every accepted event and closes the database. Events that arrive
// meanwhile are refused, so none is accepted and then lost. The first write that fails ends the
// attempt (a locked database is waited for, up to 5 s); what is lost then is counted in the log.
func (s *Store) Close() error {
	s.stopBg() // a VACUUM or the pre-fold backup can take minutes, and starts over next time
	if s.stopWriter != nil {
		s.stopWriter()
	}
	s.wwg.Wait()
	s.qmu.Lock()
	s.closing = true
	s.qmu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var err error
	for err == nil && len(s.pending)+len(s.queue) > 0 { // one flush takes pendCap events at most
		err = s.flush()
	}
	if n := len(s.pending) + len(s.queue); n > 0 {
		log.Printf("store: %d events lost at shutdown: %v", n, err)
	}
	s.bwg.Wait() // the backup reads the database; it has been told to stop, but the writes come first
	return errors.Join(err, s.db.Close())
}

// IsBusy reports whether err says that another process kept the database locked for longer than the busy timeout.
func IsBusy(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && (se.Code()&0xff == sqlite3.SQLITE_BUSY || se.Code()&0xff == sqlite3.SQLITE_LOCKED)
}
