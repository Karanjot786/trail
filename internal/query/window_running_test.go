package query

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"trail/internal/store"
)

// hourly inserts one new visitor every hour from from up to to, at 20 past the hour in UTC (never
// on the hour in a zone that is a half hour off, so no visit falls on a window's edge).
func hourly(t *testing.T, from, to time.Time) *sql.DB {
	t.Helper()
	var evs []store.Event
	first := time.Unix(from.Unix()-from.Unix()%3600, 0).Add(20 * time.Minute)
	for at, i := first, 0; at.Before(to); at, i = at.Add(time.Hour), i+1 {
		e := pv(fmt.Sprintf("v%d", i), fmt.Sprintf("s%d", i), "/", at.UnixMilli())
		e.RefHost = "www.google.com"
		evs = append(evs, e)
	}
	return fixture(t, evs...)
}

// sqlVisitors counts the people with a pageview between from and to straight from the table.
func sqlVisitors(t *testing.T, db *sql.DB, from, to int64) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(DISTINCT anon_id) FROM events WHERE site_id='s' AND is_bot=0 AND type='pageview' AND ts BETWEEN ? AND ?`,
		from, to).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Flat traffic is flat at any time of day (#22). One new visitor arrives every hour for 80 days;
// the rolling ranges used to compare the days so far, with today cut at now, with as many whole
// days, so 7 days read 14% down at 01:00 and What changed named a source that had lost visitors.
func TestRollingRangeComparesTheSameTimeOfDay(t *testing.T) {
	end := time.Date(2026, 11, 20, 23, 59, 0, 0, ist)
	db := hourly(t, end.AddDate(0, 0, -80), end)
	for _, rk := range []string{"7d", "30d", "c:2026-11-10~2026-11-20"} {
		for _, h := range []int{1, 12, 23} { // early, when the old bias was largest, midday and late
			now := time.Date(2026, 11, 20, h, 0, 0, 0, ist)
			w, err := ResolveWindow(rk, "prev", now, ist, 0)
			if err != nil {
				t.Fatal(err)
			}
			p := Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: ist, Now: now}
			st := mustStats(t, db, p)
			if st.Prev == nil {
				t.Fatalf("%s at %02d:00: no comparison", rk, h)
			}
			cur, prev := sqlVisitors(t, db, w.From, w.To), sqlVisitors(t, db, *w.PrevFrom, *w.PrevTo)
			if st.Visitors != cur || st.Prev.Visitors != prev {
				t.Errorf("%s at %02d:00: stats %d vs %d, direct SQL %d vs %d", rk, h, st.Visitors, st.Prev.Visitors, cur, prev)
			}
			if st.Visitors != st.Prev.Visitors {
				t.Errorf("%s at %02d:00: %d visitors vs %d before, want the same for flat traffic", rk, h, st.Visitors, st.Prev.Visitors)
			}
			if got, want := w.To-w.From, *w.PrevTo-*w.PrevFrom; got != want {
				t.Errorf("%s at %02d:00: window is %v long, comparison %v", rk, h, time.Duration(got)*time.Millisecond, time.Duration(want)*time.Millisecond)
			}
			ch, err := Changes(db, p)
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range ch.Items {
				if it.Kind == "source" {
					t.Errorf("%s at %02d:00: What changed reports %s %v vs %v for flat traffic", rk, h, it.Key, it.Cur, it.Prev)
				}
			}
			// The chart's dashed line ends in the bucket the solid line ends in.
			se, err := Series(db, p, "visitors", false)
			if err != nil {
				t.Fatal(err)
			}
			last := func(pts []Point) (i int) {
				for k, pt := range pts {
					if pt.V != nil {
						i = k
					}
				}
				return i
			}
			if c, pr := last(se.Points), last(se.Prev); c != pr || *se.Points[c].V != *se.Prev[pr].V {
				t.Errorf("%s at %02d:00: series ends at bucket %d with %v, comparison at %d with %v", rk, h, c, *se.Points[c].V, pr, *se.Prev[pr].V)
			}
		}
	}
}

// The comparison of a running window ends at the same wall-clock time on days when the clocks
// change, and the report counts what a direct count between the two instants finds.
func TestRunningComparisonAcrossClockChanges(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	cases := []struct {
		name, rk         string
		now              time.Time
		prevFrom, prevTo time.Time
	}{
		// Clocks went back on Nov 1: the 7 days hold the 25 hour day, the 7 before do not.
		{"autumn 7d", "7d", time.Date(2026, 11, 3, 15, 42, 0, 0, ny), time.Date(2026, 10, 21, 0, 0, 0, 0, ny), time.Date(2026, 10, 27, 15, 42, 0, 0, ny)},
		// The comparison ends on the 25 hour day itself, after the repeated hour.
		{"autumn, comparison ends on the change day", "7d", time.Date(2026, 11, 8, 15, 42, 0, 0, ny), time.Date(2026, 10, 26, 0, 0, 0, 0, ny), time.Date(2026, 11, 1, 15, 42, 0, 0, ny)},
		// Clocks went forward on Mar 8: the comparison day is the 23 hour one.
		{"spring today", "today", time.Date(2026, 3, 9, 15, 42, 0, 0, ny), time.Date(2026, 3, 8, 0, 0, 0, 0, ny), time.Date(2026, 3, 8, 15, 42, 0, 0, ny)},
		{"spring 30d", "30d", time.Date(2026, 3, 20, 9, 5, 0, 0, ny), time.Date(2026, 1, 20, 0, 0, 0, 0, ny), time.Date(2026, 2, 18, 9, 5, 0, 0, ny)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := hourly(t, c.now.AddDate(0, 0, -70), c.now)
			w, err := ResolveWindow(c.rk, "prev", c.now, ny, 0)
			if err != nil {
				t.Fatal(err)
			}
			if w.PrevFrom == nil || *w.PrevFrom != c.prevFrom.UnixMilli() || *w.PrevTo != c.prevTo.UnixMilli() {
				t.Fatalf("comparison %v – %v, want %v – %v", time.UnixMilli(*w.PrevFrom).In(ny), time.UnixMilli(*w.PrevTo).In(ny), c.prevFrom, c.prevTo)
			}
			st := mustStats(t, db, Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: ny, Now: c.now})
			cur, prev := sqlVisitors(t, db, w.From, w.To), sqlVisitors(t, db, c.prevFrom.UnixMilli(), c.prevTo.UnixMilli())
			if st.Visitors != cur || st.Prev == nil || st.Prev.Visitors != prev {
				t.Errorf("stats %d vs %+v, direct SQL %d vs %d", st.Visitors, st.Prev, cur, prev)
			}
			// One visitor an hour: the two periods differ by the hour the clocks moved, no more.
			if d := cur - prev; d < -1 || d > 1 {
				t.Errorf("%d visitors vs %d before: more than the clock change apart", cur, prev)
			}
		})
	}
}

// The goals list compares with the same period as the Overview and the goal's own page (#22): it
// used to take the stretch of the same length in milliseconds just before the range.
func TestGoalReportComparesWithTheWindow(t *testing.T) {
	now := time.Date(2026, 11, 20, 6, 0, 0, 0, ist)
	db := hourly(t, now.AddDate(0, 0, -30), now)
	g := mustGoal(t, db, Goal{Name: "Home", Kind: "page", Match: "/"})
	w, err := ResolveWindow("7d", "prev", now, ist, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: ist, Now: now}
	rep, err := GoalReport(db, p)
	if err != nil {
		t.Fatal(err)
	}
	det, err := GoalDetail(db, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := sqlVisitors(t, db, *w.PrevFrom, *w.PrevTo)
	if rep[0].Prev.Visitors != want || det.Prev == nil || det.Prev.Visitors != want || rep[0].Prev.Conversions != want {
		t.Errorf("goals list prev %+v, goal detail prev %+v, direct SQL %d", rep[0].Prev, det.Prev, want)
	}
	if rep[0].Visitors != rep[0].Prev.Visitors {
		t.Errorf("flat traffic: %d converted vs %d before", rep[0].Visitors, rep[0].Prev.Visitors)
	}
}
