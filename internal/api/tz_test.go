package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// answers serves url and fails the test when no answer comes in limit: the requests below used
// to spin for ever (#19).
func answers(t *testing.T, h http.Handler, url string, limit time.Duration) *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- get(h, url) }()
	select {
	case w := <-done:
		return w
	case <-time.After(limit):
		t.Fatalf("%s: no answer after %v", url, limit)
		return nil
	}
}

// The requests of the bug report: a zone whose daylight saving starts at midnight, over the day
// that has no midnight, by range key and by exact from and to.
func TestRequestsOverADayWithoutMidnightAnswer(t *testing.T) {
	scl, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip("no tzdata")
	}
	now := time.Date(2026, 9, 20, 10, 5, 0, 0, time.UTC)
	h := testServer(t, WithClock(func() time.Time { return now })).routes()
	from, to := time.Date(2026, 9, 1, 0, 0, 0, 0, scl).UnixMilli(), time.Date(2026, 9, 10, 0, 0, 0, 0, scl).UnixMilli()
	for _, u := range []string{
		"/api/breakdown?site=s&dim=path&range=c:2026-09-01~2026-09-10&tz=America/Santiago",
		fmt.Sprintf("/api/stats?site=s&from=%d&to=%d&tz=America/Santiago", from, to),
		fmt.Sprintf("/api/series?site=s&metric=visitors&extras=1&from=%d&to=%d&tz=America/Santiago", from, to),
		"/api/stats?site=s&range=30d&tz=America/Santiago",
		"/api/series?site=s&metric=visitors&range=12mo&tz=America/Santiago",
		"/api/changes?site=s&range=30d&tz=America/Santiago",
		"/api/heatmap?site=s&range=30d&tz=America/Santiago",
		"/api/breakdown?site=s&dim=path&range=d:2026-03-29&tz=Atlantic/Azores",
		"/api/breakdown?site=s&dim=path&range=d:2026-03-08&tz=America/Havana",
		"/api/sites/summary?site=all&range=30d&tz=America/Santiago",
	} {
		if w := answers(t, h, u, 20*time.Second); w.Code != http.StatusOK {
			t.Errorf("%s: status %d: %s", u, w.Code, w.Body)
		}
	}
	w := answers(t, h, "/api/series?site=s&metric=visitors&range=d:2026-09-06&tz=America/Santiago", 20*time.Second)
	var s struct {
		Window struct{ Label string }
		Bucket string
		Points []struct{ T int64 }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatalf("%d %s: %v", w.Code, w.Body, err)
	}
	// 6 Sep 2026 starts at 01:00 in Santiago: 23 hours, the first at 04:00 UTC.
	if s.Window.Label != "Sun, Sep 6" || s.Bucket != "hour" || len(s.Points) != 23 || s.Points[0].T != time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("series of the day = %q %s %d points from %v", s.Window.Label, s.Bucket, len(s.Points), s.Points)
	}
}
