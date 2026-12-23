package api

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// reportURLs is one request for every report route.
var reportURLs = []string{
	"/api/stats?site=s&range=7d", "/api/series?site=s&range=7d&metric=visitors&extras=1", "/api/series?site=s&range=today&metric=revenue",
	"/api/breakdown?site=s&range=7d&dim=source", "/api/breakdown?site=s&range=7d&dim=path", "/api/sites/summary?site=all&range=7d",
	"/api/changes?site=s&range=7d", "/api/heatmap?site=s&range=7d", "/api/live?site=s", "/api/visitors?site=s&range=7d",
	"/api/sessions?site=s&range=7d", "/api/journey?site=s&person=A", "/api/campaigns?site=s&range=7d", "/api/ai-referrals?site=s&range=7d",
	"/api/events?site=s&range=7d", "/api/events/detail?site=s&range=7d&name=Signup", "/api/goals/report?site=s&range=7d",
	"/api/goals/1/detail?site=s&range=7d", "/api/paths?site=s&range=7d&goal=1", "/api/funnels/1/report?site=s&range=7d",
	"/api/funnels/1/dropoff?site=s&range=7d&step=1", "/api/revenue?site=s&range=7d", "/api/revenue/breakdown?site=s&range=7d&dim=source",
	"/api/crawlers?site=s&range=7d", "/api/delivery?site=s&range=7d", "/api/ai-visibility?site=s&range=7d", "/api/agents?site=s&range=7d",
	"/api/sessions?site=s&range=7d&format=csv",
}

// getCtx serves url with ctx as the request's context.
func getCtx(h http.Handler, ctx context.Context, url string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil).WithContext(ctx))
	return w
}

// captureLog collects the log lines written until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

// A report whose client has gone away stops: it does not compute an answer nobody will read
// (#254), and it is not logged as a server error.
func TestReportsStopWhenTheClientHasGone(t *testing.T) {
	h := setup(t)
	logs := captureLog(t)
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for _, u := range reportURLs {
		if w := getCtx(h, context.Background(), u); w.Code == http.StatusInternalServerError {
			t.Errorf("%s: %d %s", u, w.Code, w.Body)
		}
		// Changes reads nothing for a site whose whole history is today: no days to compare.
		if w := getCtx(h, gone, u); w.Code != http.StatusServiceUnavailable && !strings.HasPrefix(u, "/api/changes") {
			t.Errorf("%s with the client gone: status %d %.60s, want 503 and no work", u, w.Code, w.Body)
		}
	}
	if logs.Len() != 0 {
		t.Errorf("a client that left is not a server error, but the log has:\n%s", logs)
	}
}

// The same through a share link, whose viewers hold no login.
func TestShareReportsStopWhenTheClientHasGone(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 24*time.Hour)
	logs := captureLog(t)
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for _, route := range []string{"stats", "series?metric=visitors", "breakdown?dim=source", "sessions", "visitors", "changes", "revenue"} {
		u := "/api/share/" + tok + "/" + route
		if w := getCtx(f.h, context.Background(), u); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", u, w.Code, w.Body)
		}
		if w := getCtx(f.h, gone, u); w.Code != http.StatusServiceUnavailable && route != "changes" {
			t.Errorf("%s with the client gone: status %d %.60s, want 503", route, w.Code, w.Body)
		}
	}
	if logs.Len() != 0 {
		t.Errorf("log:\n%s", logs)
	}
}
