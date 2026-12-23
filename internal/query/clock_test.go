package query

import (
	"database/sql"
	"fmt"
	"strconv"
	"testing"
	"time"

	"trail/internal/store"
)

// clockCells counts distinct visitors by local weekday (Mon=0) and hour straight from the table,
// with Go's own clock for the zone: what the hour and weekday of every pageview really were.
func clockCells(t *testing.T, db *sql.DB, loc *time.Location, from, to int64) (dow, hour map[string]int) {
	t.Helper()
	seenD, seenH := map[string]bool{}, map[string]bool{}
	dow, hour = map[string]int{}, map[string]int{}
	err := forRows(db, `SELECT ts, anon_id FROM events WHERE site_id='s' AND type='pageview' AND ts BETWEEN ? AND ?`, []any{from, to}, func(r *sql.Rows) error {
		var ts int64
		var who string
		if err := r.Scan(&ts, &who); err != nil {
			return err
		}
		at := time.UnixMilli(ts).In(loc)
		d, h := strconv.Itoa((int(at.Weekday())+6)%7), strconv.Itoa(at.Hour())
		if !seenD[d+who] {
			seenD[d+who] = true
			dow[d]++
		}
		if !seenH[h+who] {
			seenH[h+who] = true
			hour[h]++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dow, hour
}

// The hour and weekday of an event are those its own day's clock showed (#25). The breakdown and
// the filter used the offset at the end of the range for every row, so in a range that crosses a
// clock change the rows on the far side were an hour off: 10:00 before the change was counted
// under 9, half past midnight under the day before, and a heatmap cell (which is exact) disagreed
// with the Overview filtered to it.
func TestHourAndWeekdayFollowTheClockOfTheDay(t *testing.T) {
	for _, c := range []struct {
		zone     string
		from, to [3]int // the range: two calendar days, inclusive
		at       [][5]int
	}{
		// New York, clocks back on Sun Nov 1 2026 at 02:00.
		{"America/New_York", [3]int{2026, 10, 26}, [3]int{2026, 11, 8}, [][5]int{
			{2026, 10, 28, 10, 0}, {2026, 11, 4, 10, 0}, // the same hour on both sides of the change
			{2026, 10, 29, 0, 30},                                                                   // half past midnight before the change
			{2026, 11, 1, 0, 30}, {2026, 11, 1, 1, 30}, {2026, 11, 1, 3, 30}, {2026, 11, 1, 23, 30}, // the 25 hour day
		}},
		// New York, clocks forward on Sun Mar 8 2026: a year's range holds both changes.
		{"America/New_York", [3]int{2025, 12, 1}, [3]int{2026, 11, 20}, [][5]int{
			{2025, 12, 10, 10, 0}, {2026, 3, 8, 1, 30}, {2026, 3, 8, 3, 30}, {2026, 6, 10, 10, 0}, {2026, 6, 11, 23, 30}, {2026, 11, 10, 10, 0},
		}},
		// Lord Howe moves by half an hour (Oct 4 2026, 02:00 to 02:30).
		{"Australia/Lord_Howe", [3]int{2026, 9, 20}, [3]int{2026, 10, 20}, [][5]int{
			{2026, 9, 25, 10, 10}, {2026, 9, 25, 23, 45}, {2026, 10, 10, 10, 10}, {2026, 10, 4, 1, 50}, {2026, 10, 4, 2, 40},
		}},
		// No clock change: nothing may move.
		{"Asia/Kolkata", [3]int{2026, 10, 26}, [3]int{2026, 11, 8}, [][5]int{{2026, 10, 28, 10, 0}, {2026, 11, 4, 0, 15}}},
	} {
		t.Run(fmt.Sprintf("%s %v", c.zone, c.from), func(t *testing.T) {
			loc, err := time.LoadLocation(c.zone)
			if err != nil {
				t.Skip("no tzdata")
			}
			var evs []store.Event
			for i, a := range c.at {
				evs = append(evs, pv(fmt.Sprintf("v%d", i), fmt.Sprintf("s%d", i), "/", time.Date(a[0], time.Month(a[1]), a[2], a[3], a[4], 0, 0, loc).UnixMilli()))
			}
			// The repeated hour of a 25 hour day: 01:30 comes twice, an hour apart.
			if c.zone == "America/New_York" && c.from[1] == 10 {
				first := time.Date(2026, 11, 1, 1, 30, 0, 0, loc)
				evs = append(evs, pv("twice", "st", "/", first.Add(time.Hour).UnixMilli()))
			}
			db := fixture(t, evs...)
			from := dayStart(c.from[0], time.Month(c.from[1]), c.from[2], loc)
			to := dayStart(c.to[0], time.Month(c.to[1]), c.to[2]+1, loc).Add(-time.Millisecond)
			p := Params{Site: "s", Env: "all", From: from.UnixMilli(), To: to.UnixMilli(), TZ: loc,
				Win: Window{Key: "test", From: from.UnixMilli(), To: to.UnixMilli(), Bucket: "day", TZ: c.zone}, Now: to}
			wantDow, wantHour := clockCells(t, db, loc, p.From, p.To)
			for dim, want := range map[string]map[string]int{"dow": wantDow, "hour": wantHour} {
				rows, err := Breakdown(db, p, dim, "", 50)
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]int{}
				for _, r := range rows {
					got[r.Key] = r.Visitors
				}
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("%s breakdown %v, the clock says %v", dim, got, want)
				}
				// Filtering to a key keeps exactly the visitors the breakdown counted under it.
				for k, n := range want {
					fp := p
					fp.Filters = map[string]string{dim: k}
					if v := mustStats(t, db, fp).Visitors; v != n {
						t.Errorf("filter %s=%s: %d visitors, the clock says %d", dim, k, v, n)
					}
				}
			}
			// A heatmap cell and the Overview filtered to that weekday and hour agree. The heatmap
			// covers the 28 days up to the end of the range, so compare over those days.
			h, err := Heatmap(db, p)
			if err != nil {
				t.Fatal(err)
			}
			hp := p
			hp.From, hp.Win.From = h.From, h.From
			for d := range 7 {
				for hr := range 24 {
					if h.Cells[d][hr] == 0 {
						continue
					}
					fp := hp
					fp.Filters = map[string]string{"dow": strconv.Itoa(d), "hour": strconv.Itoa(hr)}
					if v := mustStats(t, db, fp).Visitors; v != h.Cells[d][hr] {
						t.Errorf("weekday %d hour %d: heatmap %d, filtered Overview %d", d, hr, h.Cells[d][hr], v)
					}
				}
			}
		})
	}
}

// offsetSQL is a constant where the clock does not change, and names every change of the range.
func TestOffsetSQL(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	ms := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 0, 0, 0, 0, ny).UnixMilli() }
	change := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC).UnixMilli() // 02:00 EDT
	for _, c := range []struct {
		p    Params
		want string
	}{
		{Params{From: ms(2026, 11, 2), To: ms(2026, 11, 9), TZ: ny}, "-18000"},
		{Params{From: ms(2026, 10, 2), To: ms(2026, 10, 9), TZ: ny}, "-14400"},
		{Params{From: ms(2026, 10, 26), To: ms(2026, 11, 9), TZ: ny}, fmt.Sprintf("(CASE WHEN e.ts<%d THEN -14400 ELSE -18000 END)", change)},
		{Params{From: ms(2026, 10, 26), To: ms(2026, 11, 9), TZ: ist}, "19800"},
		{Params{From: ms(2026, 10, 26), To: ms(2026, 11, 9)}, "0"},
		{Params{From: ms(2026, 11, 9), To: ms(2026, 10, 26), TZ: ny}, "-14400"}, // an empty range reads its end
	} {
		if got := c.p.offsetSQL("e.ts"); got != c.want {
			t.Errorf("offsetSQL(%v – %v) = %s, want %s", time.UnixMilli(c.p.From).In(ny), time.UnixMilli(c.p.To).In(ny), got, c.want)
		}
	}
	// Ten years of New York: two changes a year, each named, in order.
	p := Params{From: ms(2016, 1, 1), To: ms(2026, 1, 1), TZ: ny}
	if got, want := countOf(p.offsetSQL("ts"), " WHEN "), 20; got != want {
		t.Errorf("ten years: %d changes, want %d", got, want)
	}
}

func countOf(s, sub string) int {
	n := 0
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			n++
		}
	}
	return n
}
