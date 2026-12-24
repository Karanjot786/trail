package ingest

import (
	"net/http"
	"testing"
	"time"

	"trail/internal/query"
	"trail/internal/store"
)

// A tab left in the background and looked at again hours later sends its time on page then.
// That engage folds into its pageview (BUGS.md #121, #355), and the hours in between are
// idle time: the visit must not last that long in the reports.

// idleSite runs one page through the handler the way t.js sends it in mode m ("p" or "f"):
// every event of the page carries the session of its pageview.
type idleSite struct {
	t    *testing.T
	c    *clock
	st   *store.Store
	h    http.Handler
	head string
	k    string
	from time.Time
}

func newIdleSite(t *testing.T, m string) *idleSite {
	t.Helper()
	c, st, h := lateHandler(t, 9, 0)
	s := &idleSite{t: t, c: c, st: st, h: h, head: `"s":"s1","m":"p"`, from: c.now()}
	if m == "f" {
		s.head = `"s":"s1","m":"f","a":"anon-1","ss":"sess-1"`
	}
	return s
}

func (s *idleSite) post(body string) {
	s.t.Helper()
	w := post(s.h, `{`+s.head+`,"k":"`+s.k+`","u":"https://example.com/a",`+body+`}`)
	if w.Code != http.StatusNoContent {
		s.t.Fatalf("status %d for %s", w.Code, body)
	}
	if k := w.Header().Get("X-Trail-K"); k != "" {
		s.k = k
	}
}

// totals is what the Overview shows for the day.
func (s *idleSite) totals() query.Totals {
	s.t.Helper()
	if err := s.st.Flush(); err != nil {
		s.t.Fatal(err)
	}
	r, err := query.Stats(s.st.DB(), query.Params{Site: "s1", Env: "all", From: s.from.Add(-time.Hour).UnixMilli(), To: s.c.now().Add(time.Hour).UnixMilli(), TZ: time.UTC, Now: s.c.now()})
	if err != nil {
		s.t.Fatal(err)
	}
	return r.Totals
}

func TestTabHiddenForHoursDoesNotStretchTheVisit(t *testing.T) {
	for _, m := range []string{"p", "f"} {
		t.Run("mode "+m, func(t *testing.T) {
			s := newIdleSite(t, m)
			s.post(`"t":"pageview"`)
			s.c.add(20 * time.Second)
			s.post(`"t":"engage","e":20000`) // the tab is hidden
			s.c.add(10 * time.Hour)
			s.post(`"t":"engage","e":23000`) // looked at for 3 s, then closed
			got := s.totals()
			if got.Sessions != 1 || got.Pageviews != 1 {
				t.Fatalf("sessions=%d pageviews=%d, want 1 and 1", got.Sessions, got.Pageviews)
			}
			if got.DurationMs != 23000 {
				t.Errorf("visit duration %d ms, want the 23000 ms the page was read: the 10 idle hours are not part of it", got.DurationMs)
			}
			if ms := pageEngaged(t, s.st, `1`); ms != 23000 {
				t.Errorf("engaged_ms=%d, want 23000", ms)
			}
		})
	}
}

// Opened with a middle click, read after lunch: the first engage is the late one.
func TestBackgroundTabReadHoursLaterIsAShortVisit(t *testing.T) {
	for _, m := range []string{"p", "f"} {
		t.Run("mode "+m, func(t *testing.T) {
			s := newIdleSite(t, m)
			s.post(`"t":"pageview"`)
			s.c.add(3 * time.Hour)
			s.post(`"t":"engage","e":40000`)
			if got := s.totals(); got.Sessions != 1 || got.DurationMs != 40000 {
				t.Errorf("sessions=%d duration=%d ms, want 1 and 40000", got.Sessions, got.DurationMs)
			}
		})
	}
}

// The reason a late engage folds at all: a page really read for 45 minutes.
func TestLongReadStillCountsInFull(t *testing.T) {
	for _, m := range []string{"p", "f"} {
		t.Run("mode "+m, func(t *testing.T) {
			s := newIdleSite(t, m)
			s.post(`"t":"pageview"`)
			s.c.add(45 * time.Minute)
			s.post(`"t":"engage","e":2700000`)
			if got := s.totals(); got.Sessions != 1 || got.DurationMs != 2700000 {
				t.Errorf("sessions=%d duration=%d ms, want 1 and 2700000 (45 minutes)", got.Sessions, got.DurationMs)
			}
		})
	}
}

// Away for less than the 30 idle minutes that end a session: the break is part of the visit,
// as it always was.
func TestShortBreakStaysInTheVisit(t *testing.T) {
	for _, m := range []string{"p", "f"} {
		t.Run("mode "+m, func(t *testing.T) {
			s := newIdleSite(t, m)
			s.post(`"t":"pageview"`)
			s.c.add(2 * time.Minute)
			s.post(`"t":"engage","e":120000`)
			s.c.add(21 * time.Minute)
			s.post(`"t":"engage","e":180000`)
			if got := s.totals(); got.Sessions != 1 || got.DurationMs != 23*60000 {
				t.Errorf("sessions=%d duration=%d ms, want 1 and 1380000 (23 minutes)", got.Sessions, got.DurationMs)
			}
		})
	}
}
