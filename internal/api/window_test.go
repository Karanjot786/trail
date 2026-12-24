package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"trail/internal/auth"
	"trail/internal/meta"
)

// asToken is a request to /api/v1 as cmd/trail hands it on: with the caller's API token.
func asToken(method, url, body string) *http.Request {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	return r.WithContext(auth.WithToken(r.Context(), auth.Token{ID: "t", Name: "t", Scope: meta.ScopeWrite}))
}

func do(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// A script that sends a range or a comparison Trail cannot use is told so, instead of getting the
// last 30 days (#268) or another comparison (#271, #279). The dashboard, which shows a notice
// from window.invalid, keeps the fallback, and so does a share link.
func TestTokenGets400ForARangeTrailDoesNotKnow(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	h := testServer(t, WithClock(func() time.Time { return now })).routes()
	ms := now.UnixMilli()
	for q, want := range map[string]string{
		"range=7days":                                `bad range "7days"`,
		"range=zzz":                                  "want today, yesterday",
		"range=d:2027-01-01":                         "bad range",
		"range=c:2000-01-01~2026-12-23":              "bad range",
		"range=7d&cmp=c:2026-12-20":                  "on or before 2026-12-17",
		"range=7d&cmp=c:2030-01-01":                  "on or before 2026-12-17",
		"range=7d&cmp=bogus":                         `bad cmp "bogus"`,
		"range=7d&cmp=c:bogus":                       "bad cmp",
		"range=24h&cmp=c:2026-12-23":                 "must end before the range begins",
		fmt.Sprintf("from=%d&cmp=NONE", ms-3600_000): `bad cmp "NONE"`,
	} {
		for _, u := range []string{"/api/stats?site=s&", "/api/breakdown?site=s&dim=source&", "/api/sites/summary?site=all&"} {
			if w := do(h, asToken("GET", u+q, "")); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s%s: %d %.200s, want 400 with %q", u, q, w.Code, w.Body, want)
			}
		}
		if w := get(h, "/api/stats?site=s&"+q); w.Code != http.StatusOK {
			t.Errorf("dashboard, %s: %d %s", q, w.Code, w.Body)
		}
	}
	for _, q := range []string{"", "range=", "range=7d", "range=24h", "range=7d&cmp=c:2026-12-17", "range=7d&cmp=", "range=30d&cmp=none"} {
		if w := do(h, asToken("GET", "/api/stats?site=s&"+q, "")); w.Code != http.StatusOK {
			t.Errorf("%q: %d %s", q, w.Code, w.Body)
		}
	}
}

// range=24h is the last 24 hours, as in MCP, and an empty range does not hide from and to (#268).
func TestRange24hAndEmptyRange(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	s := testServer(t, WithClock(func() time.Time { return now }))
	ms := now.UnixMilli()
	p, err := s.params(req("/api/stats?site=s&range=24h"))
	if err != nil || p.To != ms || p.From != ms-24*3600_000 || p.Win.Bucket != "hour" || p.Win.Invalid != "" {
		t.Errorf("24h: %v, %d..%d %+v", err, p.From, p.To, p.Win)
	}
	p, err = s.params(req(fmt.Sprintf("/api/stats?site=s&range=&from=%d&to=%d", ms-3600_000, ms)))
	if err != nil || p.From != ms-3600_000 || p.To != ms {
		t.Errorf("range= with from and to: %v, %d..%d", err, p.From, p.To)
	}
	if p, err = s.params(req("/api/stats?site=s&range=")); err != nil || p.Win.Key != "30d" {
		t.Errorf("range=: %v %q", err, p.Win.Key)
	}
}

// Times in seconds (or micro- or nanoseconds) are refused, not answered with zeros of 1970 (#287).
func TestFromAndToMustBeMilliseconds(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	h := testServer(t, WithClock(func() time.Time { return now })).routes()
	sec := now.Unix()
	for _, unit := range []int64{1, 1_000_000, 1_000_000_000} {
		q := url.Values{"site": {"s"}, "from": {fmt.Sprint((sec - 60) * unit)}, "to": {fmt.Sprint(sec * unit)}}
		if w := get(h, "/api/stats?"+q.Encode()); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "milliseconds") {
			t.Errorf("unit %d: %d %s", unit, w.Code, w.Body)
		}
	}
	// The end of today, and a clock a little ahead of the server's, are fine.
	for _, q := range []string{fmt.Sprintf("from=%d&to=%d", sec*1000-3600_000, sec*1000+14*3600_000), fmt.Sprintf("from=%d&to=%d", sec*1000+5000, sec*1000+9000)} {
		if w := get(h, "/api/stats?site=s&"+q); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
}
