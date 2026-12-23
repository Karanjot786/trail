package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"trail/internal/query"
	"trail/internal/sites"
)

// heldGate is a gate with one turn, taken; release gives it back.
func heldGate(t *testing.T) (g *query.Gate, release func()) {
	t.Helper()
	g = query.NewGate(1)
	release, err := g.Enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return g, release
}

// waits serves url in the background and reports that it has not answered after a short while.
func waits(t *testing.T, h http.Handler, url string) <-chan *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- get(h, url) }()
	select {
	case w := <-done:
		t.Fatalf("%s ran without a turn: %d %s", url, w.Code, w.Body)
	case <-time.After(150 * time.Millisecond):
	}
	return done
}

// Reports run a few at a time (#252, #57): with every turn taken a report waits, and what is not
// a report (the site list, settings, a write) is answered at once.
func TestReportsWaitTheirTurn(t *testing.T) {
	g, release := heldGate(t)
	h := testServer(t, WithReportGate(g)).routes()
	stats := waits(t, h, "/api/stats?site=s&range=7d")
	export := waits(t, h, "/api/sessions?site=s&range=7d&format=csv")
	for _, u := range []string{"/api/sites", "/api/sites/s/status", "/api/goals?site=s", "/api/funnels?site=s", "/api/views?site=s"} {
		if w := answers(t, h, u, 10*time.Second); w.Code != http.StatusOK {
			t.Errorf("%s while reports wait: %d %s", u, w.Code, w.Body)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/api/goals", strings.NewReader(`{"site":"s","name":"Signup","kind":"event","match":"Signup"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Errorf("a write while reports wait: %d %s", w.Code, w.Body)
	}
	release()
	for name, done := range map[string]<-chan *httptest.ResponseRecorder{"stats": stats, "export": export} {
		select {
		case w := <-done:
			if w.Code != http.StatusOK && !(name == "export" && w.Code == http.StatusBadRequest) { // no rows to export
				t.Errorf("%s after its turn came: %d %s", name, w.Code, w.Body)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s never got its turn", name)
		}
	}
}

// A report that gets no turn in its time answers 503 and says the server is busy; one whose
// client leaves the queue returns at once; neither keeps a turn.
func TestWaitingReportGivesUpWithAReason(t *testing.T) {
	g, release := heldGate(t)
	srv := testServer(t, WithReportGate(g), WithReportTimeout(60*time.Millisecond))
	h := srv.routes()
	logs := captureLog(t)
	w := answers(t, h, "/api/stats?site=s&range=7d", 10*time.Second)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "busy with other reports") || !strings.Contains(w.Body.String(), "0.06 seconds") {
		t.Errorf("no turn in time: %d %q, want 503 that says the server is busy", w.Code, w.Body)
	}
	if !strings.Contains(logs.String(), "api /api/stats: no turn after 60ms") {
		t.Errorf("log:\n%s", logs)
	}
	logs.Reset()
	srv.timeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	left := make(chan *httptest.ResponseRecorder, 1)
	go func() { left <- getCtx(h, ctx, "/api/stats?site=s&range=7d") }()
	select {
	case w := <-left:
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("a client that left the queue: %d %s", w.Code, w.Body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a client that left kept its place in the queue")
	}
	if logs.Len() != 0 {
		t.Errorf("a client that left is not logged, but:\n%s", logs)
	}
	release()
	if w := answers(t, h, "/api/stats?site=s&range=7d", 10*time.Second); w.Code != http.StatusOK {
		t.Errorf("after the turn was given back: %d %s", w.Code, w.Body)
	}
}

// stuckWriter is a client that does not read: the first Write blocks until release is closed.
type stuckWriter struct {
	header           http.Header
	started, release chan struct{}
}

func (s *stuckWriter) Header() http.Header { return s.header }
func (s *stuckWriter) WriteHeader(int)     {}
func (s *stuckWriter) Write(p []byte) (int, error) {
	select {
	case <-s.started:
	default:
		close(s.started)
	}
	<-s.release
	return len(p), nil
}

// The turn is given back when the report is computed, not when the answer has been sent: a
// client that reads slowly must not keep other reports waiting.
func TestTurnIsGivenBackBeforeTheAnswerIsWritten(t *testing.T) {
	g := query.NewGate(1)
	h := testServer(t, WithReportGate(g)).routes()
	for _, u := range []string{"/api/stats?site=s&range=7d", "/api/breakdown?site=s&range=7d&dim=path&format=json"} {
		w := &stuckWriter{header: http.Header{}, started: make(chan struct{}), release: make(chan struct{})}
		served := make(chan struct{})
		go func() {
			defer close(served)
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, u, nil))
		}()
		select {
		case <-w.started:
		case <-served: // an export with no rows answers 400 through http.Error, which also writes
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: no answer", u)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		leave, err := g.Enter(ctx)
		cancel()
		if err != nil {
			t.Errorf("%s: the turn is still held while the answer is being written", u)
		} else {
			leave()
		}
		close(w.release)
		<-served
	}
}

// Share links wait at the same gate as the dashboard.
func TestShareLinksWaitAtTheSameGate(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 24*time.Hour)
	reg, err := sites.Open(f.db)
	if err != nil {
		t.Fatal(err)
	}
	g, release := heldGate(t)
	h := ShareHandler(f.db, reg, time.UTC, WithReportGate(g), WithReportTimeout(60*time.Millisecond))
	captureLog(t)
	if w := answers(t, h, "/api/share/"+tok+"/stats", 10*time.Second); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "busy with other reports") {
		t.Errorf("share report with no turn: %d %q", w.Code, w.Body)
	}
	if w := answers(t, h, "/api/share/"+tok+"/meta", 10*time.Second); w.Code != http.StatusOK {
		t.Errorf("share meta is not a report: %d %s", w.Code, w.Body)
	}
	release()
	if w := answers(t, h, "/api/share/"+tok+"/stats", 10*time.Second); w.Code != http.StatusOK {
		t.Errorf("share report after the turn was given back: %d %s", w.Code, w.Body)
	}
}
