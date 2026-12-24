package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// logLines collects what the log says until the test ends.
func logLines(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &b
}

func walSize(t *testing.T, s *Store) int64 {
	t.Helper()
	fi, err := os.Stat(s.path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// bigWrite puts about mb MB into the write-ahead log in one transaction.
func bigWrite(t *testing.T, s *Store, mb int) {
	t.Helper()
	if _, err := s.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<?)
		INSERT INTO events(site_id, ts, type, props) SELECT 'big', i, 'event', hex(randomblob(512)) FROM c`, mb*1000); err != nil {
		t.Fatal(err)
	}
}

func TestWALShrinksAfterALargeWrite(t *testing.T) {
	s := openTest(t)
	bigWrite(t, s, 30)
	if n := walSize(t, s); n <= walKeep {
		t.Fatalf("the log has %d MB, this test needs a larger write", n>>20)
	}
	for i := range 3 { // the next writes start the log again
		s.Enqueue(pv("/", int64(i)))
		if err := s.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if n := walSize(t, s); n > walKeep {
		t.Errorf("the log keeps %d MB", n>>20)
	}
}

// Reports that overlap leave SQLite no moment to start the log again, so it grows with every write. The writer
// makes that moment. A report that goes on too long delays it, and delays writes for a second at most.
func TestWriterEmptiesTheWAL(t *testing.T) {
	old := walMax
	walMax = 1 << 20
	defer func() { walMax = old }()
	s := openTest(t)
	reader := func() *sql.Tx {
		tx, err := s.db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	r := reader()
	for range 4 {
		bigWrite(t, s, 2)
		next := reader() // before the last one ends
		_ = r.Rollback()
		r = next
	}
	bigWrite(t, s, 1)
	grown := walSize(t, s)
	start := time.Now()
	s.trimWAL()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("an open report held the writer for %v", took)
	}
	s.trimWAL() // not again at once
	if n := walSize(t, s); n != grown {
		t.Fatalf("the log went from %d to %d bytes under a report that needs it", grown, n)
	}
	_ = r.Rollback()
	s.walNext = time.Time{}
	s.trimWAL()
	if n := walSize(t, s); n != 0 {
		t.Errorf("the log still has %d bytes", n)
	}
	s.Enqueue(pv("/after", 1))
	if err := s.Flush(); err != nil {
		t.Error(err)
	}
}

// The server's clock is set back by 3 s while a page is open: its engage is older than the pageview.
func TestEngageFoldsAfterAClockStepBack(t *testing.T) {
	evs := []Event{pv("/", 100_000), eng("/", 97_000+500, 400, 30), pv("/", 200_000), eng("/", 199_000, 99_000, 80)}
	write := func(s *Store) {
		s.EnqueueBatch(evs)
		if err := s.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	a, b := openTest(t), openTest(t)
	write(a)
	b.SetFold(false)
	write(b)
	foldAll(t, b, 100)
	for name, s := range map[string]*Store{"write path": a, "stored rows": b} {
		if n := count(t, s, "SELECT count(*) FROM events WHERE type='engage'"); n != 0 {
			t.Errorf("%s: %d engage rows left", name, n)
		}
		if n := count(t, s, "SELECT count(*) FROM events WHERE ts=100000 AND scroll_pct=80 AND engaged_ms=99000 AND dwell_ms=99000"); n != 1 {
			t.Errorf("%s: a pageview at or before the engage must win over one after it:\n%s", name, dump(t, s))
		}
	}
}

func TestUnfoldKeepsScrollWithoutTime(t *testing.T) {
	s := openTest(t)
	s.EnqueueBatch([]Event{pv("/", 1000), eng("/", 1000, 0, 60)})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if n, err := Unfold(s.db); err != nil || n != 1 {
		t.Fatalf("unfold: %d %v", n, err)
	}
	if n := count(t, s, "SELECT count(*) FROM events WHERE type='engage' AND scroll_pct=60"); n != 1 {
		t.Error("the scroll depth is lost")
	}
}

// Upgrade, roll back with unfold in the middle of the fold, collect with the older binary, upgrade again: the second
// fold covers everything and has a backup of its own.
func TestSecondUpgradeAfterUnfold(t *testing.T) {
	s := unfoldedDB(t, 30)
	if !beginFold(s) {
		t.Fatal("foldBegin refused")
	}
	if _, err := s.foldStep(40); err != nil {
		t.Fatal(err)
	}
	if _, err := Unfold(s.db); err != nil {
		t.Fatal(err)
	}
	s.EnqueueBatch([]Event{pv("/old-binary", 9e9), eng("/old-binary", 9e9+5000, 10, 10)})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	said := logLines(t)
	n, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	foldAll(t, n, 40)
	if e := count(t, n, "SELECT count(*) FROM events WHERE type='engage'"); e != 1 {
		t.Errorf("%d engage rows, want the 1 orphan", e)
	}
	if !strings.Contains(said.String(), "from an earlier upgrade") {
		t.Errorf("the log does not say that the old backup is replaced: %q", said)
	}
	b, err := Open(s.path + ".pre-fold")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if c := count(t, b, "SELECT count(*) FROM events WHERE path='/old-binary'"); c != 2 {
		t.Errorf("the backup has %d of the 2 events of the older binary", c)
	}
}

// Rolling back by restoring the backup leaves its file in place. Once the older binary has added events it is out
// of date, and the next upgrade must not take it for its own.
func TestSecondUpgradeAfterRestore(t *testing.T) {
	s := unfoldedDB(t, 3)
	if _, err := backup(t.Context(), s.db, s.path); err != nil {
		t.Fatal(err)
	}
	s.Enqueue(pv("/later", 9e9))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if !beginFold(s) {
		t.Fatal("foldBegin refused")
	}
	b, err := Open(s.path + ".pre-fold")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if c := count(t, b, "SELECT count(*) FROM events WHERE path='/later'"); c != 1 {
		t.Error("the backup does not have the event that came after the first upgrade")
	}
}

// Events that arrive while the copy is written are not in it. That must not start another copy, and another.
func TestBackupIsTakenOnce(t *testing.T) {
	s := unfoldedDB(t, 3)
	copies, old := 0, backupFn
	backupFn = func(ctx context.Context, db *sql.DB, p string) (string, error) {
		copies++
		dst, err := old(ctx, db, p)
		_, _ = db.Exec(`INSERT INTO events(site_id, ts, type) VALUES('s', 1, 'pageview')`)
		return dst, err
	}
	defer func() { backupFn = old }()
	for range 10 {
		s.foldTick()
		s.bwg.Wait()
	}
	if copies != 1 || !s.foldFinished {
		t.Errorf("%d copies, finished %v", copies, s.foldFinished)
	}
}

// A backup that fails rewrites a whole database each time, so the tries get further apart, and the log has one line.
func TestFailingBackupBacksOff(t *testing.T) {
	s := unfoldedDB(t, 3)
	said := logLines(t)
	copies, old := 0, backupFn
	backupFn = func(context.Context, *sql.DB, string) (string, error) {
		copies++
		return "", errors.New("quota exceeded")
	}
	defer func() { backupFn = old }()
	for range 20 { // as many flushes in quick succession
		s.foldTick()
		s.bwg.Wait()
	}
	if copies != 1 {
		t.Errorf("%d copies at once", copies)
	}
	for range 4 {
		s.foldNext = time.Time{} // the wait is over
		s.foldTick()
		s.bwg.Wait()
	}
	if s.foldWait < 2*time.Second {
		t.Errorf("the wait after several failures is %v", s.foldWait)
	}
	if n := strings.Count(said.String(), "quota exceeded"); n != 1 || !strings.Contains(said.String(), "TRAIL_FOLD_NO_BACKUP=1") {
		t.Errorf("%d lines: %q", n, said)
	}
	backupFn = old
	for range 5 {
		s.foldNext = time.Time{}
		s.foldTick()
		s.bwg.Wait()
	}
	if !s.foldFinished {
		t.Error("the fold did not go on once the backup worked")
	}
}

// Close must not wait minutes for a copy that starts over at the next start anyway.
func TestCloseStopsTheBackup(t *testing.T) {
	s := unfoldedDB(t, 3)
	old := backupFn
	backupFn = func(ctx context.Context, _ *sql.DB, _ string) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(20 * time.Second):
			return "", errors.New("not stopped")
		}
	}
	defer func() { backupFn = old }()
	s.foldTick()
	start := time.Now()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("Close took %v", took)
	}
}

// Beside a running server, Compact waits for whatever keeps the write-ahead log in place, here a report that takes longer
// than one try, so that the file has its new size when it returns.
func TestCompactWaitsForTheLog(t *testing.T) {
	s := unfoldedDB(t, 3)
	defer s.Close()
	bigWrite(t, s, 5)
	report, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := report.QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(2500*time.Millisecond, func() { _ = report.Rollback() })
	said := logLines(t)
	if err := Compact(s.path); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(s.path + "-wal"); err != nil || fi.Size() > 1<<20 {
		t.Errorf("the log after a compact: %v, %v", fi, err)
	}
	if strings.Contains(said.String(), "run it again") {
		t.Errorf("said %q", said)
	}
}

func TestCompactChecksTheRealNeed(t *testing.T) {
	s := unfoldedDB(t, 3)
	bigWrite(t, s, 5)
	path := s.path
	size, err := dbSize(s.db)
	if err != nil {
		t.Fatal(err)
	}
	old := freeBytesFn
	defer func() { freeBytesFn = old }()
	freeBytesFn = func(string) (uint64, bool) { return uint64(size) * 3 / 2, true } // enough for the backup only
	said := logLines(t)
	for range 5 {
		s.foldTick()
		s.bwg.Wait()
	}
	if _, ok, _ := setting(s.db, "fold_compacted"); ok || !s.foldFinished {
		t.Errorf("compacted %v, finished %v", ok, s.foldFinished)
	}
	if !strings.Contains(said.String(), `run "trail compact"`) {
		t.Errorf("no hint in %q", said)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// The command refuses too, instead of filling the disk first.
	if err := Compact(path); err == nil || !strings.Contains(err.Error(), "MB free") {
		t.Errorf("compact with 1.5 times the size free: %v", err)
	}
	// A restart with nothing new says it again, and compacts once there is room.
	freeBytesFn = func(string) (uint64, bool) { return uint64(size) * 3, true }
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.foldTick()
	if _, ok, _ := setting(s.db, "fold_compacted"); !ok {
		t.Error("a restart did not compact although there is room now")
	}
}

func TestOldRegionCodesGetTheirNames(t *testing.T) {
	RegionName = func(country, code string) (string, bool) {
		name, ok := map[string]string{"IN-MH": "Maharashtra", "US-CA": "California"}[country+"-"+code]
		return name, ok
	}
	defer func() { RegionName = nil }()
	s := unfoldedDB(t, 3)
	add := func(country, region, src string, n int) {
		for range n {
			if _, err := s.db.Exec(`INSERT INTO events(site_id, ts, type, country, region, geo_src) VALUES('s', 1, 'pageview', ?, ?, ?)`, country, region, src); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("IN", "MH", "vercel", 7)
	add("IN", "Maharashtra", "vercel", 1)
	add("US", "CA", "cloudflare", 2)
	add("US", "CA", "", 1) // from the database, which has names only: whatever this is, it stays
	add("ZZ", "9", "vercel", 1)
	if more, err := s.nameRegions(12); err != nil || !more {
		t.Fatalf("first step: more %v, %v", more, err)
	}
	for range 5 { // a restart goes on from the stored position
		s.foldTick()
		s.bwg.Wait()
	}
	rows, err := s.db.Query(`SELECT country||' '||region||' '||geo_src, count(*) FROM events WHERE country<>'' GROUP BY 1 ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s: %d", k, n))
	}
	if want := "IN Maharashtra vercel: 8, US CA : 1, US California cloudflare: 2, ZZ 9 vercel: 1"; strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
	if v, _, _ := setting(s.db, "regions_named"); v != "done" || !s.foldFinished {
		t.Errorf("state %q, finished %v", v, s.foldFinished)
	}
	_ = rows.Close()

	// A rollback with unfold lets the older binary store codes again. The next upgrade names those too.
	if _, err := Unfold(s.db); err != nil {
		t.Fatal(err)
	}
	add("IN", "MH", "vercel", 1)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	n, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	foldAll(t, n, 5000)
	for i := 0; i < 5 && !n.foldFinished; i++ {
		n.foldTick()
	}
	if c := count(t, n, "SELECT count(*) FROM events WHERE region='MH'"); c != 0 {
		t.Errorf("%d codes of the older binary left after the second upgrade", c)
	}
}

// A backup that root copied into place belongs to root. Trail must say which file it cannot write, and not start.
func TestOpenOfAFileOfAnotherUser(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write everything")
	}
	path := filepath.Join(t.TempDir(), "a.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err == nil {
		_ = s.Close()
		t.Fatal("opened a file it cannot write")
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "chown") {
		t.Errorf("error: %v", err)
	}
}

func TestServeMarksTheDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	if Served(path) {
		t.Error("served before anything ran")
	}
	if _, err := os.Stat(path + ".lock"); err == nil {
		t.Error("asking left a file behind, which could belong to root")
	}
	release, other := Serve(path)
	if other || !Served(path) {
		t.Errorf("other %v, served %v", other, Served(path))
	}
	again, other := Serve(path)
	again()
	if !other {
		t.Error("a second server is not noticed")
	}
	// The first of two servers ends, as in an overlapping restart: the other one takes over the mark.
	second, _ := Serve(path)
	release()
	for end := time.Now().Add(10 * time.Second); !Served(path); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the server that is left does not mark the database")
		}
	}
	second()
	if Served(path) {
		t.Error("still served after the end")
	}
}
