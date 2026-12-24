package sites

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"trail/internal/store"
)

// Before the writer lock, a reload that read the table first could finish last, and the site it had not seen was
// gone from memory: its events were refused although the API had said 201.
func TestParallelWritesKeepTheListCurrent(t *testing.T) {
	r, _ := open(t)
	for i := range 150 {
		if _, err := r.db.Exec(`INSERT INTO sites(id, domain, created) VALUES(?, 'x.com', 1)`, fmt.Sprintf("old-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for round := range 60 {
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				id := fmt.Sprintf("s-%d-%d", round, i)
				if _, err := r.Add(Site{ID: id, Domain: "a.com"}); err != nil {
					t.Error(err)
				}
				if i == 0 {
					if err := r.Remove(id, false); err != nil {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
		var n int
		if err := r.db.QueryRow(`SELECT count(*) FROM sites`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if got := len(r.List()); got != n {
			t.Fatalf("round %d: %d sites in memory, %d in the database", round, got, n)
		}
	}
}

func TestParallelEditsOfOneSiteKeepBoth(t *testing.T) {
	r, _ := open(t)
	for round := range 60 {
		id := fmt.Sprintf("s-%d", round)
		if _, err := r.Add(Site{ID: id, Domain: "a.com"}); err != nil {
			t.Fatal(err)
		}
		domain, origins := "b.com", []string{"c.com"}
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = r.Update(id, &domain, nil) })
		wg.Go(func() { _, _ = r.Update(id, nil, &origins) })
		wg.Wait()
		if s, _ := r.Get(id); s.Domain != domain || len(s.Origins) != 1 {
			t.Fatalf("round %d: %+v", round, s)
		}
	}
}

// Two processes on one database: what the other one added is found, without a query for each unknown id.
func TestGetFindsASiteOfAnotherProcess(t *testing.T) {
	r, st := open(t)
	other, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Add(Site{ID: "new", Domain: "a.com"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("new"); ok {
		t.Fatal("an unknown id was looked up at once: a flood of made-up ids would be a flood of queries")
	}
	r.loaded = time.Now().Add(-missEvery)
	if s, ok := r.Get("new"); !ok || s.Domain != "a.com" {
		t.Fatalf("got %+v, %v", s, ok)
	}
}

// addEvents stores n pageviews of site.
func addEvents(t *testing.T, st *store.Store, site string, n int) {
	t.Helper()
	if _, err := st.DB().Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<?)
		INSERT INTO events(site_id, ts, type, anon_id, session_id) SELECT ?, i, 'pageview', 'a'||i, 's'||i FROM c`, n, site); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, st *store.Store, table, site string) (n int) {
	t.Helper()
	if err := st.DB().QueryRow(`SELECT count(*) FROM `+table+` WHERE site_id=?`, site).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Events that were accepted just before the site was deleted are written after it. They must not come back.
func TestNoEventIsWrittenForADeletedSite(t *testing.T) {
	r, st := open(t)
	st.KnownSitesOnly()
	for _, id := range []string{"gone", "keep"} {
		if _, err := r.Add(Site{ID: id, Domain: "a.com"}); err != nil {
			t.Fatal(err)
		}
		st.EnqueueBatch([]store.Event{
			{SiteID: id, Type: "pageview", AnonID: "a", SessionID: "s", TS: 1},
			{SiteID: id, Type: "identify", AnonID: "a", UserID: "u", SessionID: "s", TS: 2},
		})
	}
	if err := r.Remove("gone", true); err != nil {
		t.Fatal(err)
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"events", "identity_map"} {
		if n := count(t, st, table, "gone"); n != 0 {
			t.Errorf("%s: %d rows of the deleted site", table, n)
		}
		if n := count(t, st, table, "keep"); n == 0 {
			t.Errorf("%s: the rows of the other site are missing", table)
		}
	}
}

// A purge gives other writers their turn, and its site cannot be added again until it is done.
func TestPurgeRunsInSteps(t *testing.T) {
	old := purgeWait
	purgeWait = 0
	defer func() { purgeWait = old }()
	r, st := open(t)
	if _, err := r.Add(Site{ID: "big", Domain: "a.com"}); err != nil {
		t.Fatal(err)
	}
	addEvents(t, st, "big", 20*purgeRows)
	if err := r.Remove("big", true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add(Site{ID: "other", Domain: "b.com"}); err != nil {
		t.Fatalf("another write during the purge: %v", err)
	}
	if n := count(t, st, "events", "big"); n == 0 {
		t.Fatal("the purge was over before the other write: it is one transaction, or this test needs more events")
	}
	if _, err := r.Add(Site{ID: "big", Domain: "a.com"}); !errors.Is(err, ErrPurging) {
		t.Fatalf("the same id during the purge: %v", err)
	}
	r.purges.Wait()
	if n := count(t, st, "events", "big"); n != 0 {
		t.Fatalf("%d events left", n)
	}
	if _, err := r.Add(Site{ID: "big", Domain: "a.com"}); err != nil {
		t.Fatalf("the same id after the purge: %v", err)
	}
}

func TestPurgeGoesOnAfterARestart(t *testing.T) {
	old := purgeWait
	purgeWait = 0
	defer func() { purgeWait = old }()
	path := filepath.Join(t.TempDir(), "s.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"big", "keep"} {
		if _, err := r.Add(Site{ID: id, Domain: "a.com"}); err != nil {
			t.Fatal(err)
		}
		addEvents(t, st, id, 20*purgeRows)
	}
	if err := r.Remove("big", true); err != nil {
		t.Fatal(err)
	}
	r.Close()
	left := count(t, st, "events", "big")
	if left == 0 {
		t.Fatal("Close did not stop the purge")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if st, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if r, err = Open(st.DB()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add(Site{ID: "big", Domain: "a.com"}); !errors.Is(err, ErrPurging) {
		t.Fatalf("add before the purge went on: %v", err)
	}
	done := make(chan struct{})
	if err := r.ResumePurges(func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if n := count(t, st, "events", "big"); n != 0 {
		t.Errorf("%d events left", n)
	}
	if n := count(t, st, "events", "keep"); n != 20*purgeRows {
		t.Errorf("the other site has %d events", n)
	}
	if _, err := r.Add(Site{ID: "big", Domain: "a.com"}); err != nil {
		t.Error(err)
	}
}

// A rollback in the middle of a purge: the older version does not know the mark and adds the site again. The next
// upgrade must not delete what the site has collected since.
func TestResumedPurgeSparesASiteThatIsBack(t *testing.T) {
	r, st := open(t)
	if _, err := st.DB().Exec(`INSERT INTO settings(key, value) VALUES('purge:back', '1');
		INSERT INTO sites(id, domain, created) VALUES('back', 'a.com', 1);
		INSERT INTO goals(site_id, name, kind, match, created) VALUES('back', 'g', 'event', 'g', 1)`); err != nil {
		t.Fatal(err)
	}
	addEvents(t, st, "back", 10)
	if err := r.ResumePurges(nil); err != nil {
		t.Fatal(err)
	}
	r.purges.Wait()
	var marks int
	if err := st.DB().QueryRow(`SELECT count(*) FROM settings WHERE key='purge:back'`).Scan(&marks); err != nil {
		t.Fatal(err)
	}
	if e, g := count(t, st, "events", "back"), count(t, st, "goals", "back"); e != 10 || g != 1 || marks != 0 {
		t.Fatalf("%d events, %d goals, %d marks", e, g, marks)
	}
}

// The steps for the tables without a rowid must reach their end too.
func TestPurgeOfManyCrawlerHits(t *testing.T) {
	r, st := open(t)
	if _, err := st.DB().Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<?)
		INSERT INTO crawl_hits(site_id, hour, bot, path, status, n, last_ts) SELECT 's', i/50*3600000, 'GPTBot', '/'||i, 2, 1, i FROM c`, 3*purgeRows); err != nil {
		t.Fatal(err)
	}
	more, err := r.purgeStep("s", 2)
	if n := count(t, st, "crawl_hits", "s"); err != nil || !more || n == 0 || n > 2*purgeRows {
		t.Fatalf("one step: %d rows left, more %v, %v", n, more, err)
	}
	if _, err := r.Add(Site{ID: "s", Domain: "a.com"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("s", true); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, "crawl_hits", "s"); n != 0 {
		t.Fatalf("%d rows left", n)
	}
}
