package query

import (
	"strings"
	"testing"
	"time"
)

var winNow = time.Date(2026, 11, 20, 10, 5, 0, 0, ist)

func at(y int, m time.Month, d, h, mi int) int64 {
	return time.Date(y, m, d, h, mi, 0, 0, ist).UnixMilli()
}

func endOf(y int, m time.Month, d int) int64 { return at(y, m, d+1, 0, 0) - 1 }

func mustWin(t *testing.T, rk, cmp string, dataStart int64) Window {
	t.Helper()
	w, err := ResolveWindow(rk, cmp, winNow, ist, dataStart)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestResolveWindow(t *testing.T) {
	nowMs := winNow.UnixMilli()
	cases := []struct {
		rk, cmp          string
		from, to, pf, pt int64
		bucket, text     string
		elapsed, noPrev  bool
	}{
		{"today", "prev", at(2026, 11, 20, 0, 0), nowMs, at(2026, 11, 19, 0, 0), at(2026, 11, 19, 10, 5), "hour",
			"vs Thu, Nov 19 up to 10:05 (same hours yesterday)", true, false},
		{"yesterday", "prev", at(2026, 11, 19, 0, 0), endOf(2026, 11, 19), at(2026, 11, 18, 0, 0), endOf(2026, 11, 18), "hour",
			"vs Wed, Nov 18 (the day before)", false, false},
		{"d:2026-11-12", "prev", at(2026, 11, 12, 0, 0), endOf(2026, 11, 12), at(2026, 11, 11, 0, 0), endOf(2026, 11, 11), "hour",
			"vs Wed, Nov 11 (the day before)", false, false},
		{"wtd", "prev", at(2026, 11, 16, 0, 0), nowMs, at(2026, 11, 9, 0, 0), at(2026, 11, 13, 10, 5), "day",
			"vs Nov 9 – Nov 13 up to 10:05 (same days last week)", true, false},
		{"mtd", "prev", at(2026, 11, 1, 0, 0), nowMs, at(2026, 10, 1, 0, 0), at(2026, 10, 20, 10, 5), "day",
			"vs Oct 1 – Oct 20 up to 10:05 (same days last month)", true, false},
		{"lastmonth", "prev", at(2026, 10, 1, 0, 0), endOf(2026, 10, 31), at(2026, 9, 1, 0, 0), endOf(2026, 9, 30), "day",
			"vs Sep 1 – Sep 30 (the month before)", false, false},
		// A running window is compared up to the same time of day (#22): these three used to end
		// with the whole last day (endOf Oct 21, Nov 13, Jul 30) against a window that ends at 10:05.
		{"30d", "prev", at(2026, 10, 22, 0, 0), nowMs, at(2026, 9, 22, 0, 0), at(2026, 10, 21, 10, 5), "day",
			"vs Sep 22 – Oct 21 up to 10:05 (the previous 30 days)", true, false},
		{"7d", "", at(2026, 11, 14, 0, 0), nowMs, at(2026, 11, 7, 0, 0), at(2026, 11, 13, 10, 5), "day",
			"vs Nov 7 – Nov 13 up to 10:05 (the previous 7 days)", true, false},
		{"30d", "c:2026-07-01", at(2026, 10, 22, 0, 0), nowMs, at(2026, 7, 1, 0, 0), at(2026, 7, 30, 10, 5), "day",
			"vs Jul 1 – Jul 30 up to 10:05 (the period you chose)", true, false},
		{"90d", "prev", at(2026, 8, 23, 0, 0), nowMs, at(2026, 5, 25, 0, 0), at(2026, 8, 22, 10, 5), "day",
			"vs May 25 – Aug 22 up to 10:05 (the previous 90 days)", true, false},
		{"12mo", "prev", at(2025, 11, 21, 0, 0), nowMs, at(2024, 11, 21, 0, 0), at(2025, 11, 20, 10, 5), "day",
			"vs Nov 21, 2024 – Nov 20, 2025 up to 10:05 (the previous 365 days)", true, false}, // a range over two years names them
		{"c:2026-11-10~2026-11-20", "prev", at(2026, 11, 10, 0, 0), nowMs, at(2026, 10, 30, 0, 0), at(2026, 11, 9, 10, 5), "day",
			"vs Oct 30 – Nov 9 up to 10:05 (the previous 11 days)", true, false},
		{"today", "c:2026-11-12", at(2026, 11, 20, 0, 0), nowMs, at(2026, 11, 12, 0, 0), at(2026, 11, 12, 10, 5), "hour",
			"vs Thu, Nov 12 up to 10:05 (the period you chose)", true, false},
		// A window that has ended is compared with whole days, as before.
		{"c:2026-11-02~2026-11-08", "c:2026-10-01", at(2026, 11, 2, 0, 0), endOf(2026, 11, 8), at(2026, 10, 1, 0, 0), endOf(2026, 10, 7), "day",
			"vs Oct 1 – Oct 7 (the period you chose)", false, false},
		{"30d", "none", at(2026, 10, 22, 0, 0), nowMs, 0, 0, "day", "no comparison", true, true},
		{"c:2026-11-02~2026-11-08", "prev", at(2026, 11, 2, 0, 0), endOf(2026, 11, 8), at(2026, 10, 26, 0, 0), endOf(2026, 11, 1), "day",
			"vs Oct 26 – Nov 1 (the previous 7 days)", false, false},
	}
	for _, c := range cases {
		t.Run(c.rk+"/"+c.cmp, func(t *testing.T) {
			w := mustWin(t, c.rk, c.cmp, 0)
			if w.From != c.from || w.To != c.to {
				t.Errorf("from/to = %v – %v, want %v – %v", time.UnixMilli(w.From).In(ist), time.UnixMilli(w.To).In(ist),
					time.UnixMilli(c.from).In(ist), time.UnixMilli(c.to).In(ist))
			}
			if c.noPrev {
				if w.PrevFrom != nil || w.PrevTo != nil || !w.Basis.None {
					t.Errorf("want no prev, got %+v", w)
				}
			} else if w.PrevFrom == nil || *w.PrevFrom != c.pf || *w.PrevTo != c.pt {
				t.Errorf("prev = %v, want %v – %v", w, time.UnixMilli(c.pf).In(ist), time.UnixMilli(c.pt).In(ist))
			}
			if w.Bucket != c.bucket || w.Basis.Text != c.text || w.Elapsed != c.elapsed {
				t.Errorf("bucket %q text %q elapsed %v; want %q %q %v", w.Bucket, w.Basis.Text, w.Elapsed, c.bucket, c.text, c.elapsed)
			}
			if w.TZ != "Asia/Kolkata" || w.Label == "" {
				t.Errorf("tz %q label %q", w.TZ, w.Label)
			}
		})
	}
}

func TestWindowInvalidKey(t *testing.T) {
	for _, k := range []string{"bogus", "d:2027-01-01", "c:2026-12-01~2026-12-03", "d:x"} {
		w := mustWin(t, k, "prev", 0)
		if w.Key != "30d" || w.Invalid != k {
			t.Errorf("%s: key %q invalid %q", k, w.Key, w.Invalid)
		}
	}
	if w := mustWin(t, "", "", 0); w.Key != "30d" || w.Invalid != "" {
		t.Errorf("empty key: %+v", w)
	}
}

func TestWindowClamped(t *testing.T) {
	w := mustWin(t, "90d", "prev", at(2026, 11, 1, 9, 30))
	if !w.Clamped || w.From != at(2026, 11, 1, 0, 0) {
		t.Fatalf("clamped %v from %v", w.Clamped, time.UnixMilli(w.From).In(ist))
	}
	if w.PrevFrom != nil || !w.Basis.None || w.Basis.Text != "no data before Nov 1 to compare with" {
		t.Fatalf("prev before data start: %+v", w.Basis)
	}
}

// A site that began inside the earlier period grew by hundreds of percent against its first day or two.
func TestWindowEarlierPeriodPartlyWithoutData(t *testing.T) {
	w := mustWin(t, "7d", "prev", at(2026, 11, 12, 9, 0)) // the earlier period is Nov 7 to 13
	if w.PrevFrom != nil || !w.Basis.None || w.Basis.Text != "the data starts on Nov 12, too late to compare with Nov 7 – Nov 13" {
		t.Errorf("two days of seven: %+v", w.Basis)
	}
	if w := mustWin(t, "30d", "prev", at(2026, 9, 23, 9, 0)); w.PrevFrom == nil { // from Sep 22
		t.Errorf("29 days of 30: %+v", w.Basis)
	}
	to := winNow.UnixMilli()
	if w := ExactWindow(to-10*24*3600_000, to, "prev", winNow, ist, to-12*24*3600_000); w.PrevFrom != nil || !w.Basis.None {
		t.Errorf("exact times, two days of ten: %+v", w.Basis)
	}
}

func TestWindowCustomCmpClamped(t *testing.T) {
	w := mustWin(t, "7d", "c:2020-01-01", at(2026, 9, 3, 12, 0))
	// The 7 days are running, so the chosen period ends at the same time of day (#22), not with Sep 9.
	if !w.Basis.Custom || w.PrevFrom == nil || *w.PrevFrom != at(2026, 9, 3, 0, 0) || *w.PrevTo != at(2026, 9, 9, 10, 5) {
		t.Fatalf("custom cmp: %+v", w)
	}
	// On a new site the range itself starts at the first day with data: that is no comparison.
	if n := mustWin(t, "7d", "c:2026-10-01", at(2026, 11, 18, 9, 0)); !n.Basis.None || n.PrevFrom != nil {
		t.Fatalf("a new site is compared with itself: %+v", n.Basis)
	}
	// The period that was chosen has no data; the text says which one stands in for it.
	if w.Basis.Text != "vs Sep 3 – Sep 9 up to 10:05 (the first days with data)" {
		t.Fatalf("text %q", w.Basis.Text)
	}
}

// A comparison that cannot be made as asked is never named "the period you chose" (#271, #279):
// the usual comparison stands in for the dashboard, and CmpInvalid has the reason for the API and MCP.
func TestWindowCmpThatCannotBeUsed(t *testing.T) {
	for _, c := range []struct{ rk, cmp, reason string }{
		{"7d", "c:2026-11-15", "on or before 2026-11-14"}, // was moved to Nov 14: the window against itself
		{"7d", "c:2030-01-01", "on or before 2026-11-14"},
		{"lastmonth", "c:2026-11-10", "on or before 2026-10-21"}, // was moved to Oct 21 – Nov 20
		{"today", "c:2026-11-21", "on or before 2026-11-20"},
		{"7d", "c:2026-02-30", "bad cmp"}, {"7d", "c:", "bad cmp"}, {"7d", "bogus", "bad cmp"}, {"7d", "NONE", "bad cmp"},
	} {
		w, def := mustWin(t, c.rk, c.cmp, 0), mustWin(t, c.rk, "prev", 0)
		if !strings.Contains(w.CmpInvalid, c.reason) {
			t.Errorf("%s %s: reason %q, want %q", c.rk, c.cmp, w.CmpInvalid, c.reason)
		}
		if w.Basis != def.Basis || *w.PrevFrom != *def.PrevFrom || *w.PrevTo != *def.PrevTo {
			t.Errorf("%s %s: %+v, want the usual comparison %+v", c.rk, c.cmp, w.Basis, def.Basis)
		}
	}
	// An earlier start that overlaps the window, up to the window's own first day, is what was asked for.
	for _, cmp := range []string{"prev", "none", "", "c:2026-11-10", "c:2026-11-14"} {
		w := mustWin(t, "7d", cmp, 0)
		if w.CmpInvalid != "" || w.Basis.Custom != strings.HasPrefix(cmp, "c:") {
			t.Errorf("%q: reason %q custom %v", cmp, w.CmpInvalid, w.Basis.Custom)
		}
	}
	from, to := exactIST()
	for cmp, reason := range map[string]string{"c:2026-11-19": "end before", "c:x": "bad cmp", "bogus": "bad cmp", "prev": "", "none": "", "": "", "c:2026-11-15": ""} {
		w := ExactWindow(from, to, cmp, winNow, ist, 0)
		if (reason == "") != (w.CmpInvalid == "") || !strings.Contains(w.CmpInvalid, reason) {
			t.Errorf("exact window, %q: reason %q, want %q", cmp, w.CmpInvalid, reason)
		}
	}
}

func TestWindowLastBucket(t *testing.T) {
	if w := mustWin(t, "today", "prev", 0); w.LastBucket != 10 {
		t.Fatalf("today last bucket = %d", w.LastBucket)
	}
	if w := mustWin(t, "yesterday", "prev", 0); w.LastBucket != 23 {
		t.Fatalf("yesterday last bucket = %d", w.LastBucket)
	}
	if w := mustWin(t, "30d", "prev", 0); w.LastBucket != 29 {
		t.Fatalf("30d last bucket = %d", w.LastBucket)
	}
}

func TestWindowDSTDayBuckets(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	now := time.Date(2026, 11, 20, 10, 5, 0, 0, ny)
	w, err := ResolveWindow("c:2026-10-30~2026-11-03", "prev", now, ny, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := BucketStarts(w, ny)
	if len(b) != 5 {
		t.Fatalf("%d buckets, want 5", len(b))
	}
	if got := time.Duration(b[3]-b[2]) * time.Millisecond; got != 25*time.Hour {
		t.Fatalf("Nov 1 bucket is %v, want 25h", got)
	}
	for i, s := range b {
		if tt := time.UnixMilli(s).In(ny); tt.Hour() != 0 || tt.Day() != 30+i && tt.Day() != i-1 {
			t.Errorf("bucket %d starts %v", i, tt)
		}
	}
	// A 25-hour day viewed by the hour has 25 buckets.
	d, _ := ResolveWindow("d:2026-11-01", "prev", now, ny, 0)
	if n := len(BucketStarts(d, ny)); n != 25 {
		t.Fatalf("Nov 1 hours = %d, want 25", n)
	}
}

func TestLabels(t *testing.T) {
	a := time.Date(2026, 9, 22, 0, 0, 0, 0, ist)
	if DayLabel(a) != "Sep 22" || RangeLabel(a, a.AddDate(0, 0, 29)) != "Sep 22 – Oct 21" || RangeLabel(a, a) != "Sep 22" {
		t.Fatal(DayLabel(a), RangeLabel(a, a.AddDate(0, 0, 29)))
	}
	// Across years the days alone would read "Dec 24 – Dec 23", or even as one day.
	if got := RangeLabel(a, a.AddDate(1, 0, 0)); got != "Sep 22, 2026 – Sep 22, 2027" {
		t.Fatal(got)
	}
	w, err := ResolveWindow("12mo", "prev", winNow, ist, 0)
	if err != nil || !strings.Contains(w.Basis.Text, ", 2025") || !strings.Contains(w.Basis.Text, ", 2024 – ") {
		t.Fatalf("12mo basis = %q %v", w.Basis.Text, err)
	}
}

func exactIST() (from, to int64) {
	return winNow.Add(-24 * time.Hour).UnixMilli(), winNow.UnixMilli()
}

func TestExactWindow24h(t *testing.T) {
	from, to := exactIST()
	w := ExactWindow(from, to, "prev", winNow, ist, 0)
	if w.Bucket != "hour" || w.From != from || w.To != to || !w.Elapsed {
		t.Fatalf("%+v", w)
	}
	if w.PrevTo == nil || *w.PrevTo != from-1 || *w.PrevFrom != from-(to-from) {
		t.Fatalf("prev %v %v", w.PrevFrom, w.PrevTo)
	}
	if w.Basis.Short != "prev. 24 hours" || w.Basis.None {
		t.Fatalf("%+v", w.Basis)
	}
}

func TestExactWindowKolkataHourBuckets(t *testing.T) {
	from, to := exactIST()
	w := ExactWindow(from, to, "prev", winNow, ist, 0)
	bs := BucketStarts(w, ist)
	want := time.Date(2026, 11, 19, 10, 0, 0, 0, ist).UnixMilli()
	if bs[0] != want {
		t.Fatalf("first bucket %v, want %v", time.UnixMilli(bs[0]).In(ist), time.UnixMilli(want).In(ist))
	}
	for _, b := range bs {
		if tm := time.UnixMilli(b).In(ist); tm.Minute() != 0 || tm.Second() != 0 {
			t.Fatalf("bucket off the hour: %v", tm)
		}
	}
	if lb := bs[w.LastBucket]; lb > to || to-lb >= 3600_000 {
		t.Fatalf("lastBucket %d (%v) does not hold now", w.LastBucket, time.UnixMilli(lb).In(ist))
	}
}

func TestExactWindowLong(t *testing.T) {
	to := winNow.UnixMilli()
	w := ExactWindow(to-10*24*3600_000, to, "prev", winNow, ist, 0)
	if w.Bucket != "day" || w.Basis.Short != "prev. 10 days" {
		t.Fatalf("%+v", w)
	}
}

func TestExactWindowNoEarlierData(t *testing.T) {
	from, to := exactIST()
	w := ExactWindow(from, to, "prev", winNow, ist, from+3600_000)
	if !w.Basis.None || w.PrevFrom != nil || w.PrevTo != nil {
		t.Fatalf("%+v", w)
	}
	if w.From != from {
		t.Fatalf("from was clamped: %d", w.From)
	}
	n := ExactWindow(from, to, "none", winNow, ist, 0)
	if !n.Basis.None || n.PrevFrom != nil {
		t.Fatalf("%+v", n)
	}
}

func TestExactWindowCustomComparison(t *testing.T) {
	from, to := exactIST()
	w := ExactWindow(from, to, "c:2026-11-15", winNow, ist, 0)
	wantFrom := time.Date(2026, 11, 15, 10, 5, 0, 0, ist).UnixMilli()
	if w.PrevFrom == nil || *w.PrevFrom != wantFrom || *w.PrevTo != wantFrom+(to-from)-1 || !w.Basis.Custom {
		t.Fatalf("%v %v %+v", w.PrevFrom, w.PrevTo, w.Basis)
	}
	o := ExactWindow(from, to, "c:2026-11-19", winNow, ist, 0) // overlaps the window: ignored
	if *o.PrevTo != from-1 || o.Basis.Custom {
		t.Fatalf("overlap not ignored: %v %+v", o.PrevTo, o.Basis)
	}
}

func TestDataStart(t *testing.T) {
	db := fixture(t, pv("A", "sa", "/", t0+hour), pv("B", "sb", "/", t0))
	if got, err := DataStart(db, "s"); err != nil || got != t0 {
		t.Fatalf("got %d %v, want %d", got, err, t0)
	}
	if got, err := DataStart(db, "empty"); err != nil || got != 0 {
		t.Fatalf("empty site: %d %v", got, err)
	}
}

// Hour buckets start on the hour in every zone (#26). Lord Howe moves its clocks by half an hour,
// and the grid stepped a fixed 60 minutes from midnight, so for the rest of a clock-change day
// every bucket started at half past and a visit at 22:40 was drawn under 22:30. A bucket now ends
// where the next local hour begins; the one that holds the change is 90 minutes long.
func TestHourBucketsStartOnTheHourWhereClocksMoveByHalfAnHour(t *testing.T) {
	lh, err := time.LoadLocation("Australia/Lord_Howe")
	if err != nil {
		t.Skip("no tzdata")
	}
	for _, c := range []struct {
		day   string
		n     int
		long  int // the bucket that holds the change
		hours float64
	}{
		{"2026-10-04", 23, 1, 23.5}, // 02:00 becomes 02:30: the hour from 01:00 runs to 03:00
		{"2026-04-05", 24, 1, 24.5}, // 02:00 becomes 01:30: the hour from 01:00 runs 90 minutes
		{"2026-10-05", 24, -1, 24},  // an ordinary day
	} {
		w, err := ResolveWindow("d:"+c.day, "prev", time.Date(2026, 11, 20, 10, 5, 0, 0, lh), lh, 0)
		if err != nil {
			t.Fatal(err)
		}
		b := BucketStarts(w, lh)
		if len(b) != c.n || b[0] != w.From {
			t.Errorf("%s: %d buckets from %v, want %d from midnight", c.day, len(b), time.UnixMilli(b[0]).In(lh), c.n)
		}
		for i, s := range b {
			at := time.UnixMilli(s).In(lh)
			if at.Minute() != 0 || at.Second() != 0 || at.Format(time.DateOnly) != c.day {
				t.Errorf("%s: bucket %d starts at %v, want on the hour of that day", c.day, i, at)
			}
			if i > 0 {
				want := time.Hour
				if i-1 == c.long {
					want = 90 * time.Minute
				}
				if got := time.Duration(s-b[i-1]) * time.Millisecond; got != want {
					t.Errorf("%s: bucket %d is %v long, want %v", c.day, i-1, got, want)
				}
			}
		}
		if got := float64(w.To+1-w.From) / 3600_000; got != c.hours {
			t.Errorf("%s: the day is %v hours, want %v", c.day, got, c.hours)
		}
		// A visit at 22:40 is counted in the bucket that starts at 22:00, and the table agrees.
		visit := time.Date(w.fromTime(lh).Year(), w.fromTime(lh).Month(), w.fromTime(lh).Day(), 22, 40, 0, 0, lh)
		db := fixture(t, pv("A", "sa", "/", visit.UnixMilli()))
		se, err := Series(db, Params{Site: "s", Env: "all", From: w.From, To: w.To, Win: w, TZ: lh, Now: time.UnixMilli(w.To)}, "visitors", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, pt := range se.Points {
			at := time.UnixMilli(pt.T).In(lh)
			var n int
			end := time.Date(at.Year(), at.Month(), at.Day(), at.Hour()+1, 0, 0, 0, lh).UnixMilli() // the next local hour
			if err := db.QueryRow(`SELECT count(DISTINCT anon_id) FROM events WHERE type='pageview' AND ts>=? AND ts<?`, pt.T, end).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if pt.V == nil || int(*pt.V) != n || (n == 1) != (at.Hour() == 22 && at.Minute() == 0) {
				t.Errorf("%s: bucket %v has %v, direct SQL %d", c.day, at.Format("15:04"), pt.V, n)
			}
		}
	}
	// Whole-hour zones keep their grid: 23 and 25 buckets of one hour in New York.
	ny, _ := time.LoadLocation("America/New_York")
	for day, n := range map[string]int{"2026-03-08": 23, "2026-11-01": 25, "2026-11-02": 24} {
		w, _ := ResolveWindow("d:"+day, "prev", time.Date(2026, 11, 20, 10, 5, 0, 0, ny), ny, 0)
		b := BucketStarts(w, ny)
		if len(b) != n {
			t.Errorf("New York %s: %d buckets, want %d", day, len(b), n)
		}
		for i := 1; i < len(b); i++ {
			if b[i]-b[i-1] != 3600_000 {
				t.Errorf("New York %s: bucket %d is %d ms", day, i-1, b[i]-b[i-1])
			}
		}
	}
}

func (w Window) fromTime(loc *time.Location) time.Time { return time.UnixMilli(w.From).In(loc) }

// Every hour bucket of every day of two years starts on the hour, in zones whose offset or
// daylight saving is not a whole number of hours, and where the day begins at 01:00.
func TestHourBucketsOnTheHourAllYear(t *testing.T) {
	for _, name := range []string{"Australia/Lord_Howe", "Asia/Kathmandu", "Pacific/Chatham", "Asia/Kolkata", "America/St_Johns",
		"America/Santiago", "Atlantic/Azores", "Antarctica/Troll", "America/New_York", "Europe/Berlin"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skip("no tzdata")
		}
		for d := range 730 {
			from := dayStart(2025, 1, 1+d, loc)
			to := endMs(from)
			b := bucketStarts(from.UnixMilli(), to, "hour", loc)
			// 22 to 26: Troll moves its clocks by two hours.
			if len(b) < 22 || len(b) > 26 || b[0] != from.UnixMilli() || b[len(b)-1] > to {
				t.Fatalf("%s %s: %d buckets, first %v", name, from.Format(time.DateOnly), len(b), time.UnixMilli(b[0]).In(loc))
			}
			for i, s := range b {
				at := time.UnixMilli(s).In(loc)
				if at.Minute() != 0 || at.Second() != 0 || i > 0 && s <= b[i-1] || at.Format(time.DateOnly) != from.Format(time.DateOnly) {
					t.Fatalf("%s %s: bucket %d starts at %v", name, from.Format(time.DateOnly), i, at)
				}
			}
		}
	}
}
