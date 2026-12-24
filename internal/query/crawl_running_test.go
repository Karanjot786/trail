package query

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"trail/internal/store"
)

// flatCrawls is flat AI traffic from from up to to: 10 GPTBot requests in every hour (stored by
// the hour, as ingest stores them) and one visit from ChatGPT at 20 past every hour.
func flatCrawls(t *testing.T, from, to time.Time) *sql.DB {
	t.Helper()
	withCrawlerInfo(t)
	var evs []store.Event
	first := time.Unix(from.Unix()-from.Unix()%3600, 0)
	var hours []int64
	for at, i := first, 0; at.Before(to); at, i = at.Add(time.Hour), i+1 {
		hours = append(hours, at.UnixMilli())
		evs = append(evs, landing(fmt.Sprintf("v%d", i), fmt.Sprintf("s%d", i), "/docs", "chatgpt.com", at.Add(20*time.Minute).UnixMilli()))
	}
	db := fixture(t, evs...)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hours {
		if _, err := tx.Exec(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, n, last_ts) VALUES('s',?,'GPTBot','/docs',200,10,?)`, h, h+minute); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db
}

// sqlCrawls sums the crawler requests whose hour lies between from and to straight from the table.
func sqlCrawls(t *testing.T, db *sql.DB, from, to int64) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT coalesce(sum(n),0) FROM crawl_hits WHERE site_id='s' AND hour BETWEEN ? AND ?`, from, to).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// sqlAISessions counts the sessions that landed from chatgpt.com between from and to.
func sqlAISessions(t *testing.T, db *sql.DB, from, to int64) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(DISTINCT session_id) FROM events WHERE site_id='s' AND type='pageview' AND referrer_host='chatgpt.com' AND ts BETWEEN ? AND ?`,
		from, to).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// crawlParams resolves a range as the API does.
func crawlParams(t *testing.T, rk string, now time.Time, loc *time.Location) Params {
	t.Helper()
	w, err := ResolveWindow(rk, "prev", now, loc, 0)
	if err != nil {
		t.Fatal(err)
	}
	return Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: loc, Now: now}
}

// Today on the crawler report and the AI visibility funnel is the last 7 days up to now. Its
// comparison was 7 whole days, so flat crawler traffic read 10% down at 06:00 (#22). It ends at
// the same time of day now, as Last 7 days does, and both reports count what a direct count
// between the same instants finds.
func TestCrawlerTodayComparesTheSameTimeOfDay(t *testing.T) {
	end := time.Date(2026, 11, 20, 23, 59, 0, 0, ist)
	db := flatCrawls(t, end.AddDate(0, 0, -20), end)
	for _, clock := range [][2]int{{1, 0}, {6, 0}, {12, 0}, {15, 42}, {23, 0}} {
		now := time.Date(2026, 11, 20, clock[0], clock[1], 0, 0, ist)
		at := now.Format("15:04")
		p := crawlParams(t, "today", now, ist)
		c, err := Crawlers(db, p)
		if err != nil {
			t.Fatal(err)
		}
		w := c.Window
		if w.PrevFrom == nil || c.PrevTotal == nil {
			t.Fatalf("%s: no comparison: %+v", at, w)
		}
		wantFrom, wantTo := time.Date(2026, 11, 7, 0, 0, 0, 0, ist), time.Date(2026, 11, 13, clock[0], clock[1], 0, 0, ist)
		if *w.PrevFrom != wantFrom.UnixMilli() || *w.PrevTo != wantTo.UnixMilli() {
			t.Errorf("%s: comparison %v – %v, want %v – %v", at, time.UnixMilli(*w.PrevFrom).In(ist), time.UnixMilli(*w.PrevTo).In(ist), wantFrom, wantTo)
		}
		if got, want := w.To-w.From, *w.PrevTo-*w.PrevFrom; got != want {
			t.Errorf("%s: window is %v long, comparison %v", at, time.Duration(got)*time.Millisecond, time.Duration(want)*time.Millisecond)
		}
		if cur, prev := sqlCrawls(t, db, w.From, w.To), sqlCrawls(t, db, wantFrom.UnixMilli(), wantTo.UnixMilli()); c.Total != cur || *c.PrevTotal != prev {
			t.Errorf("%s: crawlers %d vs %d, direct SQL %d vs %d", at, c.Total, *c.PrevTotal, cur, prev)
		}
		if c.Total != *c.PrevTotal || c.Total == 0 {
			t.Errorf("%s: %d requests vs %d before, want the same for flat traffic", at, c.Total, *c.PrevTotal)
		}
		if !strings.Contains(w.Basis.Text, "up to "+at) {
			t.Errorf("%s: basis %q does not say where the comparison ends", at, w.Basis.Text)
		}
		// Last 7 days covers the same days and compares the same period.
		c7, err := Crawlers(db, crawlParams(t, "7d", now, ist))
		if err != nil {
			t.Fatal(err)
		}
		if c7.Total != c.Total || *c7.PrevTotal != *c.PrevTotal || *c7.Window.PrevFrom != *w.PrevFrom || *c7.Window.PrevTo != *w.PrevTo {
			t.Errorf("%s: today %d vs %d, last 7 days %d vs %d", at, c.Total, *c.PrevTotal, c7.Total, *c7.PrevTotal)
		}

		v, err := AIVisibility(db, p)
		if err != nil {
			t.Fatal(err)
		}
		if v.Window.PrevTo == nil || *v.Window.PrevTo != wantTo.UnixMilli() {
			t.Fatalf("%s: AI visibility window %+v", at, v.Window)
		}
		s := steps(v)
		if val(s["crawled"].Value) != c.Total || val(s["crawled"].Prev) != *c.PrevTotal {
			t.Errorf("%s: crawled %d vs %d, crawler report %d vs %d", at, val(s["crawled"].Value), val(s["crawled"].Prev), c.Total, *c.PrevTotal)
		}
		cur, prev := sqlAISessions(t, db, w.From, w.To), sqlAISessions(t, db, wantFrom.UnixMilli(), wantTo.UnixMilli())
		if val(s["visited"].Value) != cur || val(s["visited"].Prev) != prev || cur != prev {
			t.Errorf("%s: visited %d vs %d, direct SQL %d vs %d, want the same for flat traffic", at, val(s["visited"].Value), val(s["visited"].Prev), cur, prev)
		}
	}
}

// A single day that has ended is still compared with 7 whole days, and says nothing about a time.
func TestCrawlerPastDayComparesWholeDays(t *testing.T) {
	end := time.Date(2026, 11, 20, 23, 59, 0, 0, ist)
	db := flatCrawls(t, end.AddDate(0, 0, -20), end)
	now := time.Date(2026, 11, 20, 6, 0, 0, 0, ist)
	for _, rk := range []string{"yesterday", "d:2026-11-17"} {
		p := crawlParams(t, rk, now, ist)
		last := time.UnixMilli(p.To).In(ist)
		c, err := Crawlers(db, p)
		if err != nil {
			t.Fatal(err)
		}
		w := c.Window
		wantFrom, wantTo := dayAt(last, -13).UnixMilli(), dayAt(last, -6).UnixMilli()-1
		if w.PrevFrom == nil || *w.PrevFrom != wantFrom || *w.PrevTo != wantTo || w.From != wantTo+1 || w.To != endMs(last) {
			t.Fatalf("%s: window %+v", rk, w)
		}
		if strings.Contains(w.Basis.Text, "up to") {
			t.Errorf("%s: basis %q names a time for whole days", rk, w.Basis.Text)
		}
		if c.Total != 7*240 || *c.PrevTotal != 7*240 || c.Total != sqlCrawls(t, db, w.From, w.To) || *c.PrevTotal != sqlCrawls(t, db, wantFrom, wantTo) {
			t.Errorf("%s: %d vs %d, want 1680 each", rk, c.Total, *c.PrevTotal)
		}
		v, err := AIVisibility(db, p)
		if err != nil {
			t.Fatal(err)
		}
		if s := steps(v); val(s["crawled"].Value) != 7*240 || val(s["crawled"].Prev) != 7*240 || val(s["visited"].Value) != val(s["visited"].Prev) {
			t.Errorf("%s: AI visibility steps %+v", rk, v.Steps)
		}
	}
}

// On days when the clocks change the comparison of Today still ends at the same wall-clock time,
// and the numbers are a direct count between the two instants.
func TestCrawlerTodayAcrossClockChanges(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	cases := []struct {
		name             string
		now              time.Time
		prevFrom, prevTo time.Time
		orTo             time.Time // the other reading of a clock time that the day skips
	}{
		// Clocks went back on Nov 1: the 7 days hold the 25 hour day, the 7 before do not.
		{"autumn", time.Date(2026, 11, 3, 15, 42, 0, 0, ny), time.Date(2026, 10, 21, 0, 0, 0, 0, ny), time.Date(2026, 10, 27, 15, 42, 0, 0, ny), time.Time{}},
		// The comparison ends on the 25 hour day itself, after the repeated hour.
		{"autumn, comparison ends on the change day", time.Date(2026, 11, 8, 15, 42, 0, 0, ny), time.Date(2026, 10, 26, 0, 0, 0, 0, ny), time.Date(2026, 11, 1, 15, 42, 0, 0, ny), time.Time{}},
		// Clocks went forward on Mar 8 at 02:00: 02:30 does not exist on the comparison's last day.
		// It is read as 01:30 before the change or 03:30 after it, both on that day.
		{"spring, a time the comparison day skips", time.Date(2026, 3, 15, 2, 30, 0, 0, ny), time.Date(2026, 3, 2, 0, 0, 0, 0, ny),
			time.Date(2026, 3, 8, 1, 30, 0, 0, ny), time.Date(2026, 3, 8, 3, 30, 0, 0, ny)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := flatCrawls(t, c.now.AddDate(0, 0, -20), c.now)
			r, err := Crawlers(db, crawlParams(t, "today", c.now, ny))
			if err != nil {
				t.Fatal(err)
			}
			w := r.Window
			if w.PrevFrom == nil || *w.PrevFrom != c.prevFrom.UnixMilli() || (*w.PrevTo != c.prevTo.UnixMilli() && *w.PrevTo != c.orTo.UnixMilli()) {
				t.Fatalf("comparison %v – %v, want %v – %v", time.UnixMilli(*w.PrevFrom).In(ny), time.UnixMilli(*w.PrevTo).In(ny), c.prevFrom, c.prevTo)
			}
			if *w.PrevTo >= w.From {
				t.Fatalf("comparison ends at %d, inside the window that starts at %d", *w.PrevTo, w.From)
			}
			cur, prev := sqlCrawls(t, db, w.From, w.To), sqlCrawls(t, db, c.prevFrom.UnixMilli(), *w.PrevTo)
			if r.Total != cur || *r.PrevTotal != prev {
				t.Errorf("crawlers %d vs %d, direct SQL %d vs %d", r.Total, *r.PrevTotal, cur, prev)
			}
			// 10 requests an hour: the two periods differ by the hour the clocks moved, no more.
			if d := cur - prev; d < -10 || d > 10 {
				t.Errorf("%d requests vs %d before: more than the clock change apart", cur, prev)
			}
		})
	}
}

// An exact window (API from/to, the MCP "24h") that ends inside a day is widened to the days up to
// that instant, and compared up to the same time of day too, whether or not it ends now.
func TestCrawlerExactWindowComparesTheSameTimeOfDay(t *testing.T) {
	end := time.Date(2026, 11, 20, 23, 59, 0, 0, ist)
	db := flatCrawls(t, end.AddDate(0, 0, -20), end)
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, ist)
	for _, to := range []time.Time{now, time.Date(2026, 11, 18, 14, 0, 0, 0, ist)} {
		w := ExactWindow(to.Add(-24*time.Hour).UnixMilli(), to.UnixMilli(), "prev", now, ist, 0)
		c, err := Crawlers(db, Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: ist, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		cw := c.Window
		wantFrom, wantTo := dayAt(to, -13).UnixMilli(), to.AddDate(0, 0, -7).UnixMilli()
		if cw.From != dayAt(to, -6).UnixMilli() || cw.To != to.UnixMilli() || cw.PrevFrom == nil || *cw.PrevFrom != wantFrom || *cw.PrevTo != wantTo {
			t.Fatalf("to %v: window %+v", to, cw)
		}
		if c.Total != *c.PrevTotal || c.Total != sqlCrawls(t, db, cw.From, cw.To) || *c.PrevTotal != sqlCrawls(t, db, wantFrom, wantTo) {
			t.Errorf("to %v: %d vs %d, want the same for flat traffic and as direct SQL", to, c.Total, *c.PrevTotal)
		}
	}
}

// A single day that is over is widened to the seven days that end on it, and is called by those
// dates: it was "Last 7 days", whatever day was asked for (#280).
func TestCrawlWindowOfAPastDayNamesItsDates(t *testing.T) {
	db := fixture(t)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, ist)
	for rk, want := range map[string][2]string{
		"d:2026-12-01":            {"c:2026-11-25~2026-12-01", "Nov 25 – Dec 1"},
		"c:2026-11-10~2026-11-10": {"c:2026-11-04~2026-11-10", "Nov 4 – Nov 10"},
		"yesterday":               {"c:2026-12-16~2026-12-22", "Dec 16 – Dec 22"},
		"today":                   {"7d", "Last 7 days"},
		"d:2026-12-23":            {"7d", "Last 7 days"},
	} {
		c, err := Crawlers(db, crawlParams(t, rk, now, ist))
		if err != nil {
			t.Fatal(err)
		}
		v, err := AIVisibility(db, crawlParams(t, rk, now, ist))
		if err != nil {
			t.Fatal(err)
		}
		if c.Window.Key != want[0] || c.Window.Label != want[1] || v.Window.Key != want[0] {
			t.Errorf("%s: crawlers %q %q, ai visibility %q; want %q", rk, c.Window.Key, c.Window.Label, v.Window.Key, want)
		}
		if w := c.Window; time.UnixMilli(w.To).In(ist).Sub(time.UnixMilli(w.From).In(ist)) > 7*24*time.Hour || !strings.Contains(w.Basis.Why, "widened") {
			t.Errorf("%s: %+v", rk, w)
		}
	}
}
