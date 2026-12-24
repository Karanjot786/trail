package query

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// allZones loads every zone of the database the server embeds: time/tzdata is generated from
// GOROOT/lib/time/zoneinfo.zip, so the zones are read from that file. Without it (a toolchain
// packaged without the archive) the system database is walked instead.
func allZones(t testing.TB) []*time.Location {
	t.Helper()
	var out []*time.Location
	if zr, err := zip.OpenReader(filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip")); err == nil {
		defer zr.Close()
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			if loc, err := time.LoadLocationFromTZData(f.Name, data); err == nil {
				out = append(out, loc)
			}
		}
	} else {
		root := "/usr/share/zoneinfo"
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := strings.TrimPrefix(p, root+"/")
			if strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/") || name != strings.TrimSuffix(name, ".tab") {
				return nil
			}
			if loc, err := time.LoadLocation(name); err == nil {
				out = append(out, loc)
			}
			return nil
		})
	}
	if len(out) < 300 {
		t.Skipf("no zone database to walk (%d zones found)", len(out))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// transitions lists the instants in [from, to) at which loc's offset or name changes.
func transitions(loc *time.Location, from, to time.Time) []time.Time {
	var out []time.Time
	for t := from.In(loc); ; {
		_, end := t.ZoneBounds()
		if end.IsZero() || !end.Before(to) {
			return out
		}
		if !end.After(t) {
			// Past the zone file's last listed change, ZoneBounds can answer an end that is not
			// after t (seen on 31 December of leap years). Step over it.
			t = t.Add(24 * time.Hour)
			continue
		}
		if _, a := end.Add(-time.Second).Zone(); func() bool { _, b := end.Zone(); return a != b }() {
			out = append(out, end)
		}
		t = end
	}
}

type civil struct {
	y int
	m time.Month
	d int
}

func civilOf(t time.Time) civil { y, m, d := t.Date(); return civil{y, m, d} }

func (c civil) add(n int) civil {
	return civilOf(time.Date(c.y, c.m, c.d+n, 0, 0, 0, 0, time.UTC))
}

func (c civil) before(o civil) bool {
	return time.Date(c.y, c.m, c.d, 0, 0, 0, 0, time.UTC).Before(time.Date(o.y, o.m, o.d, 0, 0, 0, 0, time.UTC))
}

// watchdog fails the test when fn has not returned in limit: a calendar loop that never ends is
// the bug these tests guard (#19), and a hung test binary would hide which zone did it.
func watchdog(t *testing.T, limit time.Duration, where *atomic.Value, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("still running after %v at %v", limit, where.Load())
	}
}

// Every calendar day of every zone has one start: the first instant that shows the date. Days
// are checked around every offset change the zone ever had or will have (1850 to 2100) and for
// every day of 2025 to 2028.
func TestDayStartEveryZone(t *testing.T) {
	zones := allZones(t)
	var where atomic.Value
	where.Store("start")
	var late, skipped, checked int
	watchdog(t, 3*time.Minute, &where, func() {
		for zi, loc := range zones {
			// Under the race detector every eighth zone (see TestWindowsEveryZone), and always
			// Pacific/Apia, which skipped 30 Dec 2011: the sample must hold a day that does not
			// exist, or the check at the end fails for a reason that is not a bug.
			if raceOn && zi%8 != 0 && loc.String() != "Pacific/Apia" {
				continue
			}
			days := map[civil]bool{}
			for _, tr := range transitions(loc, time.Date(1850, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
				for _, c := range []civil{civilOf(tr.In(loc)), civilOf(tr.Add(-time.Millisecond).In(loc))} {
					for n := -2; n <= 2; n++ {
						days[c.add(n)] = true
					}
				}
			}
			for c := (civil{2025, 1, 1}); c.y < 2029; c = c.add(1) {
				days[c] = true
			}
			for c := range days {
				where.Store(loc.String() + " " + time.Date(c.y, c.m, c.d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly))
				checked++
				s := dayStart(c.y, c.m, c.d, loc)
				next := dayStart(c.y, c.m, c.d+1, loc)
				got := civilOf(s)
				if got.before(c) {
					t.Errorf("%v: day starts at %v, which is an earlier date", where.Load(), s)
					continue
				}
				if prev := civilOf(s.Add(-time.Millisecond)); !prev.before(c) {
					t.Errorf("%v: day starts at %v, but the instant before is already %v", where.Load(), s, prev)
				}
				if next.Before(s) || next.Sub(s) > 50*time.Hour {
					t.Errorf("%v: day runs %v to %v", where.Load(), s, next)
				}
				switch {
				case got != c: // the zone has no such day
					skipped++
					if !next.Equal(s) {
						t.Errorf("%v: a skipped day must start with the next one: %v, %v", where.Load(), s, next)
					}
				case !next.After(s):
					t.Errorf("%v: the next day starts at %v, not after %v", where.Load(), next, s)
				case s.Hour() != 0 || s.Minute() != 0 || s.Second() != 0:
					late++
				}
				if d := dayAt(s, 1); !d.Equal(next) && got == c {
					t.Errorf("%v: dayAt(+1) = %v, want %v", where.Load(), d, next)
				}
				// No instant comes before the start of its own date, also where the clock is set back
				// over midnight and a date returns (Antarctica/Casey, 5 Mar 2010).
				for _, x := range []time.Time{s, s.Add(time.Second), s.Add(90 * time.Minute), s.Add(5 * time.Hour), next.Add(-time.Second)} {
					if own := dayAt(x, 0); own.After(x) {
						t.Errorf("%v: %v is before the start of its own date, %v", where.Load(), x, own)
					}
				}
			}
		}
	})
	t.Logf("%d zones, %d days checked: %d start after midnight, %d do not exist", len(zones), checked, late, skipped)
	if late == 0 || skipped == 0 {
		t.Errorf("found %d late days and %d skipped days; the zone database has both", late, skipped)
	}
}

// dayStart reads the zone's offset 26 h before a midnight, at it and 26 h after, and relies on two
// facts about the zone database: no offset reaches 16 h, and no two changes of a zone's offset
// are closer than 26 h (the closest are a week apart). A database that breaks either fails here.
func TestZoneDatabaseFitsDayStart(t *testing.T) {
	for _, loc := range allZones(t) {
		var last time.Time
		for _, tr := range transitions(loc, time.Date(1800, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
			_, a := tr.Add(-time.Second).In(loc).Zone()
			_, b := tr.In(loc).Zone()
			if max(a, b) > 16*3600 || min(a, b) < -16*3600 {
				t.Errorf("%v: offset %d or %d s at %v is beyond 16 h", loc, a, b, tr)
			}
			if !last.IsZero() && tr.Sub(last) < 72*time.Hour {
				t.Errorf("%v: the offset changes at %v and again at %v", loc, last, tr)
			}
			last = tr
		}
	}
}

func TestDayStartKnownDays(t *testing.T) {
	z := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		zone, day, want, note string
	}{
		{"America/Santiago", "2026-09-06", "2026-09-06T04:00:00Z", "00:00 does not exist: the day starts at 01:00 -03"},
		{"America/Santiago", "2026-09-07", "2026-09-07T03:00:00Z", "the day after"},
		{"Atlantic/Azores", "2026-03-29", "2026-03-29T01:00:00Z", "00:00 does not exist: 01:00 +00"},
		{"America/Havana", "2026-03-08", "2026-03-08T05:00:00Z", "00:00 does not exist: 01:00 -04"},
		{"America/Havana", "2026-11-01", "2026-11-01T04:00:00Z", "00:00 runs twice: the first one"},
		{"Asia/Beirut", "2026-03-29", "2026-03-28T22:00:00Z", "00:00 does not exist: 01:00 +03"},
		{"America/Sao_Paulo", "2018-02-18", "2018-02-18T03:00:00Z", "23:00 runs twice the evening before: the one midnight"},
		{"Pacific/Apia", "2011-12-29", "2011-12-29T10:00:00Z", "the day before the skipped one"},
		{"Pacific/Apia", "2011-12-30", "2011-12-30T10:00:00Z", "the day does not exist: it starts with 31 Dec"},
		{"Pacific/Apia", "2011-12-31", "2011-12-30T10:00:00Z", "the day after the skipped one"},
		{"Asia/Kolkata", "2026-11-20", "2026-11-19T18:30:00Z", "no daylight saving"},
		{"Europe/Berlin", "2026-03-29", "2026-03-28T23:00:00Z", "the change is at 02:00, midnight is unaffected"},
		{"UTC", "2026-02-29", "2026-03-01T00:00:00Z", "a date past the month end rolls over"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Skip("no tzdata")
		}
		d, ok := parseDay(c.day, loc)
		if c.day == "2026-02-29" {
			d, ok = dayStart(2026, 2, 29, loc), true
		}
		if !ok || !d.Equal(z(c.want)) {
			t.Errorf("%s %s starts %v (%v), want %s: %s", c.zone, c.day, d.UTC().Format(time.RFC3339), ok, c.want, c.note)
		}
	}
}

// The request of the bug report: a window over the day Santiago has no midnight.
func TestWindowOverGapDay(t *testing.T) {
	scl, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip("no tzdata")
	}
	now := time.Date(2026, 9, 20, 10, 5, 0, 0, scl)
	var where atomic.Value
	where.Store("America/Santiago")
	watchdog(t, 20*time.Second, &where, func() {
		w, err := ResolveWindow("c:2026-09-01~2026-09-10", "prev", now, scl, 0)
		if err != nil {
			t.Error(err)
			return
		}
		if b := BucketStarts(w, scl); len(b) != 10 || b[5] != time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC).UnixMilli() {
			t.Errorf("c: range has %d buckets %v, want 10 with 6 Sep starting 04:00Z", len(b), b)
		}
		if w.Label != "Sep 1 – Sep 10" || w.Basis.Dates != "Aug 22 – Aug 31" {
			t.Errorf("labels %q, %q", w.Label, w.Basis.Dates)
		}
		d, err := ResolveWindow("d:2026-09-06", "prev", now, scl, 0)
		if err != nil {
			t.Error(err)
			return
		}
		from, to := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC).UnixMilli(), time.Date(2026, 9, 7, 3, 0, 0, 0, time.UTC).UnixMilli()-1
		if d.From != from || d.To != to || d.Label != "Sun, Sep 6" || d.Bucket != "hour" {
			t.Errorf("d: window = %d..%d %q %s, want %d..%d \"Sun, Sep 6\" hour", d.From, d.To, d.Label, d.Bucket, from, to)
		}
		if b := BucketStarts(d, scl); len(b) != 23 || b[0] != from {
			t.Errorf("the gap day has %d hour buckets from %v, want 23 from %d", len(b), b, from)
		}
		// The exact {from,to} form over the same days (this one used to append buckets without end).
		e := ExactWindow(time.Date(2026, 9, 1, 12, 0, 0, 0, scl).UnixMilli(), time.Date(2026, 9, 10, 12, 0, 0, 0, scl).UnixMilli(), "prev", now, scl, 0)
		if b := BucketStarts(e, scl); len(b) != 10 {
			t.Errorf("exact window has %d buckets, want 10", len(b))
		}
		lp := Params{From: e.From, To: e.To}
		if b, kind := legacyBuckets(lp, scl); len(b.starts) != 10 || kind != "day" || b.starts[5] != from {
			t.Errorf("legacy grid has %d %s buckets %v, want 10 day buckets", len(b.starts), kind, b.starts)
		}
	})
}

// skips reports whether the date before t's does not exist in t's zone.
func skips(t time.Time) bool {
	return dayAt(t, -1).Equal(dayAt(t, 0))
}

// checkWindow asserts that w and its bucket grids are well formed: bounded, sorted, covering.
func checkWindow(t *testing.T, id string, w Window, loc *time.Location, days int) {
	t.Helper()
	if w.From > w.To {
		t.Errorf("%s: from %d is after to %d", id, w.From, w.To)
		return
	}
	grid := func(name string, from, to int64) []int64 {
		b := bucketStarts(from, to, w.Bucket, loc)
		if len(b) == 0 || len(b) > maxBuckets {
			t.Errorf("%s: %s has %d buckets", id, name, len(b))
			return b
		}
		if !sort.SliceIsSorted(b, func(i, j int) bool { return b[i] < b[j] }) {
			t.Errorf("%s: %s buckets are not in order: %v", id, name, b)
		}
		// An hour grid runs to the end of the last day (hours not begun yet read null), a day grid ends in the window.
		if b[0] > from || w.Bucket == "day" && b[len(b)-1] > to {
			t.Errorf("%s: %s buckets %d..%d do not cover %d..%d", id, name, b[0], b[len(b)-1], from, to)
		}
		if w.Bucket == "day" && b[0] != from && name == "window" && !strings.HasPrefix(id, "exact") {
			t.Errorf("%s: the first day bucket %d is not the window start %d", id, b[0], from)
		}
		// 48 h of window at most, to the end of a last day that may itself run 48 h (a repeated date).
		if w.Bucket == "hour" && (from-b[0] >= 3600000 || len(b) > 97) {
			t.Errorf("%s: %s hour grid starts %d for %d with %d buckets", id, name, b[0], from, len(b))
		}
		return b
	}
	b := grid("window", w.From, w.To)
	if w.LastBucket < 0 || w.LastBucket >= max(len(b), 1) {
		t.Errorf("%s: last bucket %d of %d", id, w.LastBucket, len(b))
	}
	// One bucket per calendar day; one fewer when the zone skipped the date the window would start on.
	if days > 0 && w.Bucket == "day" && len(b) != days && !(len(b) == days-1 && skips(time.UnixMilli(w.From).In(loc))) {
		t.Errorf("%s: %d day buckets, want %d", id, len(b), days)
	}
	if days == 1 && w.Bucket != "hour" {
		t.Errorf("%s: a one-day window is bucketed by %s", id, w.Bucket)
	}
	if w.PrevFrom != nil {
		if *w.PrevFrom > *w.PrevTo {
			t.Errorf("%s: comparison from %d is after to %d", id, *w.PrevFrom, *w.PrevTo)
			return
		}
		grid("comparison", *w.PrevFrom, *w.PrevTo)
	}
}

// Every range key resolves, in every zone, around every change of the zone's clock from 2022 to
// 2030 and around every change of more than an hour the zone ever had (the dates that are skipped
// or repeated whole), for day and hour buckets alike. The bug was a loop that never ended (#19),
// so the whole walk runs under a watchdog.
func TestWindowsEveryZone(t *testing.T) {
	zones := allZones(t)
	var where atomic.Value
	where.Store("start")
	var n int
	watchdog(t, 5*time.Minute, &where, func() {
		for zi, loc := range zones {
			if raceOn && zi%8 != 0 {
				continue // the race detector finds nothing in calendar arithmetic and makes it ten times slower
			}
			var at []time.Time
			for _, tr := range transitions(loc, time.Date(1850, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)) {
				_, a := tr.Add(-time.Second).In(loc).Zone()
				_, b := tr.In(loc).Zone()
				if tr.Year() >= 2022 || a-b > 3600 || b-a > 3600 {
					at = append(at, tr)
				}
			}
			if len(at) == 0 { // a zone that never changes its clock in the period
				at = append(at, time.Date(2026, 3, 1, 0, 0, 0, 0, loc), time.Date(2028, 2, 29, 12, 0, 0, 0, loc))
			}
			for ti, tr := range at {
				day := tr.In(loc).Format(time.DateOnly)
				c1, c2 := tr.Add(-72*time.Hour).In(loc).Format(time.DateOnly), tr.Add(72*time.Hour).In(loc).Format(time.DateOnly)
				cmps := []string{"prev", "none", "c:" + c1, "c:" + day}
				// now: just before the change, just after, the next day, and three weeks on (the
				// change is then inside every multi-day window, or inside its comparison).
				for i, now := range []time.Time{tr.Add(-time.Millisecond), tr.Add(30 * time.Minute), tr.Add(26 * time.Hour), tr.Add(20 * 24 * time.Hour)} {
					now = now.In(loc)
					for j, r := range []struct {
						key  string
						days int
					}{{"today", 1}, {"yesterday", 1}, {"wtd", 0}, {"mtd", 0}, {"lastmonth", 0}, {"7d", 7}, {"30d", 30},
						{"d:" + day, 0}, {"c:" + c1 + "~" + c2, 0}, {"90d", 90}, {"12mo", 365}} {
						if r.days >= 90 && i != 3 {
							continue // the long grids are the slow ones; once per change
						}
						cmp := cmps[(ti+i+j)%len(cmps)]
						dataStart := int64(0)
						if (ti+i+j)%3 == 0 {
							dataStart = tr.Add(-36 * time.Hour).UnixMilli()
						}
						id := loc.String() + " " + r.key + " cmp=" + cmp + " now=" + now.Format(time.RFC3339)
						where.Store(id)
						n++
						w, err := ResolveWindow(r.key, cmp, now, loc, dataStart)
						if err != nil {
							t.Errorf("%s: %v", id, err)
							continue
						}
						d := r.days
						if dataStart != 0 || w.Invalid != "" {
							d = 0 // clamped to the first event, or a day in the future: no fixed length
						}
						checkWindow(t, id, w, loc, d)
					}
					// The exact {from,to} form: day buckets over ten days and hour buckets over 40 hours.
					for j, span := range []time.Duration{120 * time.Hour, 20 * time.Hour} {
						id := "exact " + loc.String() + " " + span.String() + " now=" + now.Format(time.RFC3339)
						where.Store(id)
						n++
						checkWindow(t, id, ExactWindow(tr.Add(-span).UnixMilli(), tr.Add(span).UnixMilli(), cmps[(ti+i+j)%len(cmps)], now, loc, 0), loc, 0)
					}
				}
			}
			if t.Failed() {
				return // one zone's failures are enough to read
			}
		}
	})
	t.Logf("%d zones, %d windows", len(zones), n)
}

// Every report finishes for windows over a day without a midnight, and puts the day's events in
// the day's buckets.
func TestReportsFinishOverGapDay(t *testing.T) {
	scl, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip("no tzdata")
	}
	ms := func(d, h, mi int) int64 { return time.Date(2026, 9, d, h, mi, 0, 0, scl).UnixMilli() }
	db := fixture(t,
		pv("A", "sa", "/", ms(5, 23, 30)), // the evening before
		pv("B", "sb", "/", ms(6, 1, 0)),   // the first instant of the gap day (01:00; there is no 00:00)
		pv("C", "sc", "/a", ms(6, 1, 30)), purchase("C", "sc", ms(6, 2, 0), 19, ""),
		pv("D", "sd", "/", ms(6, 23, 59)),
		pv("E", "se", "/", ms(7, 0, 0)),
	)
	now := time.Date(2026, 9, 8, 10, 5, 0, 0, scl)
	var where atomic.Value
	where.Store("start")
	watchdog(t, 2*time.Minute, &where, func() {
		wins := map[string]Window{}
		for _, rk := range []string{"30d", "7d", "wtd", "mtd", "yesterday", "d:2026-09-06", "c:2026-09-01~2026-09-10"} {
			w, err := ResolveWindow(rk, "prev", now, scl, 0)
			if err != nil || w.Invalid != "" {
				t.Errorf("%s: %v, invalid %q", rk, err, w.Invalid)
				return
			}
			wins[rk] = w
		}
		wins["exact"] = ExactWindow(ms(1, 12, 0), ms(7, 12, 0), "prev", now, scl, 0)
		wins["exact hours"] = ExactWindow(ms(5, 12, 0), ms(6, 12, 0), "prev", now, scl, 0)
		for rk, w := range wins {
			if raceOn && rk != "d:2026-09-06" && rk != "exact" {
				continue // seconds each under the race detector: one window of hours and one of days
			}
			where.Store(rk)
			p := Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: scl, Now: now}
			for name, v := range allReports(t, db, p) {
				if strings.HasPrefix(v, "error: ") && name != "revenuebreakdown utm_campaign" {
					t.Errorf("%s over %s: %s", name, rk, v)
				}
			}
		}
		day := Params{Site: "s", Env: "all", From: wins["d:2026-09-06"].From, To: wins["d:2026-09-06"].To, Win: wins["d:2026-09-06"], TZ: scl, Now: now}
		s := mustSeries(t, db, day, "visitors", false)
		if len(s.Points) != 23 || *s.Points[0].V != 2 || *s.Points[22].V != 1 || len(s.Prev) != 24 || *s.Prev[23].V != 1 {
			t.Errorf("gap day series: %d points (first %v, last %v), %d before", len(s.Points), *s.Points[0].V, *s.Points[len(s.Points)-1].V, len(s.Prev))
		}
		if st := mustStats(t, db, day); st.Totals.Visitors != 3 || st.Prev == nil || st.Prev.Visitors != 1 || st.Totals.RevenueMinor != 1900 {
			t.Errorf("gap day stats = %+v, before %+v", st.Totals, st.Prev)
		}
		week := Params{Site: "s", Env: "all", From: wins["7d"].From, To: wins["7d"].To, Win: wins["7d"], TZ: scl, Now: now}
		s = mustSeries(t, db, week, "visitors", false)
		got := []float64{}
		for _, pt := range s.Points {
			got = append(got, *pt.V)
		}
		if len(got) != 7 || got[3] != 1 || got[4] != 3 || got[5] != 1 { // 5, 6 and 7 Sep
			t.Errorf("7d series over the gap day = %v, want 1, 3, 1 on 5 to 7 Sep", got)
		}
	})
}
