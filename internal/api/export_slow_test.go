package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// connWriter stands in for a connection: it has a write deadline that the handler can move, as
// the real one does through http.ResponseController. It notes how long each write was given,
// and refuses writes from the failAt-th on, as a connection does once its deadline has passed.
type connWriter struct {
	mu       sync.Mutex
	header   http.Header
	deadline time.Time
	given    []time.Duration // the time left on the deadline at each write
	sizes    []int
	failAt   int // 0: never
}

func (c *connWriter) Header() http.Header { return c.header }
func (c *connWriter) WriteHeader(int)     {}
func (c *connWriter) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return nil
}
func (c *connWriter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failAt > 0 && len(c.sizes) >= c.failAt {
		return 0, os.ErrDeadlineExceeded
	}
	left := time.Duration(0) // no deadline was set: the server's whole-response limit applies
	if !c.deadline.IsZero() {
		left = time.Until(c.deadline)
	}
	c.given = append(c.given, left)
	c.sizes = append(c.sizes, len(p))
	return len(p), nil
}

// seedExport stores n events for site s, each with props of about size bytes that compress badly.
func seedExport(t *testing.T, srv *server, n, size int) {
	t.Helper()
	tx, err := srv.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	var sb strings.Builder
	x := uint64(88172645463325252)
	for i := range n {
		sb.Reset()
		sb.WriteString(`{"k":"`)
		for sb.Len() < size {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			fmt.Fprintf(&sb, "%016x", x)
		}
		sb.WriteString(`"}`)
		if _, err := tx.Exec(`INSERT INTO events(site_id, ts, type, anon_id, session_id, path, name, props, env) VALUES('s', ?, 'pageview', ?, ?, ?, '', ?, 'production')`,
			now-int64(n-i)*1000, fmt.Sprintf("a%d", i), fmt.Sprintf("x%d", i), fmt.Sprintf("/p/%d", i), sb.String()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// Both exports give every piece they send a time limit of its own, instead of sharing the
// server's limit for a whole response (#255, #267): the raw event export, and a report saved
// as CSV or JSON. A piece is small, so the limit means "the client has stopped reading".
func TestExportsGiveEachPieceItsOwnTime(t *testing.T) {
	srv := testServer(t)
	seedExport(t, srv, 900, 300)
	h := srv.routes()
	for _, u := range []string{
		"/api/sites/s/export",
		"/api/sessions?site=s&range=7d&format=csv",
		"/api/sessions?site=s&range=7d&format=json",
		"/api/visitors?site=s&range=7d&format=csv",
	} {
		w := &connWriter{header: http.Header{}}
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, u, nil))
		total := 0
		for i, left := range w.given {
			total += w.sizes[i]
			if left < srv.stall-5*time.Second || left > srv.stall {
				t.Fatalf("%s: write %d of %d bytes had %v left, want a fresh %v", u, i, w.sizes[i], left, srv.stall)
			}
			if w.sizes[i] > exportPiece {
				t.Fatalf("%s: one write of %d bytes under one limit, want at most %d", u, w.sizes[i], exportPiece)
			}
		}
		if total < 32<<10 {
			t.Fatalf("%s: only %d bytes in %d writes; the export is too small to test", u, total, len(w.sizes))
		}
		// The server flushes its own buffer after the handler: that needs a fresh limit too.
		if left := time.Until(w.deadline); left < srv.stall-5*time.Second {
			t.Errorf("%s: %v left for the final flush, want a fresh %v", u, left, srv.stall)
		}
	}
	// A report that is not an export is answered as before, under the server's own limit.
	w := &connWriter{header: http.Header{}}
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/sessions?site=s&range=7d", nil))
	if len(w.sizes) == 0 || !w.deadline.IsZero() {
		t.Errorf("a plain report moved the write deadline (%v) or wrote nothing (%d writes)", w.deadline, len(w.sizes))
	}
	if srv.stall != writeStall || writeStall < 10*time.Second {
		t.Errorf("stall = %v, writeStall = %v", srv.stall, writeStall)
	}
}

// A client that stops reading is still dropped: when a piece is not taken in time the export
// ends, and the log says so.
func TestStalledExportIsDropped(t *testing.T) {
	srv := testServer(t)
	seedExport(t, srv, 900, 300)
	h := srv.routes()
	logs := captureLog(t)
	for _, u := range []string{"/api/sites/s/export", "/api/sessions?site=s&range=7d&format=csv"} {
		w := &connWriter{header: http.Header{}, failAt: 2}
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, u, nil))
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: the export went on after its client stalled", u)
		}
		if len(w.sizes) != 2 {
			t.Errorf("%s: %d writes after the connection timed out at the third", u, len(w.sizes))
		}
	}
	if n := strings.Count(logs.String(), "i/o timeout"); n < 2 {
		t.Errorf("want both stalled exports in the log, got:\n%s", logs)
	}
}
