package query

import (
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
)

// maxCustomDays bounds a custom range (c:A~B) so one request cannot ask for decades of buckets.
const maxCustomDays = 3660

// rangeLabels are the human names of the preset ranges.
var rangeLabels = map[string]string{
	"today": "Today", "yesterday": "Yesterday", "wtd": "This week", "mtd": "This month",
	"lastmonth": "Last month", "7d": "Last 7 days", "30d": "Last 30 days", "90d": "Last 90 days", "12mo": "Last 12 months",
}

// DayLabel formats a day as "Nov 12".
func DayLabel(t time.Time) string { return t.Format("Jan 2") }

// RangeLabel formats a day range as "Sep 22 – Oct 21", or one day as "Sep 22". A range that
// crosses years names both: "Dec 24, 2025 – Dec 23, 2026".
func RangeLabel(from, to time.Time) string {
	if sameDay(from, to) {
		return DayLabel(from)
	}
	if from.Year() != to.Year() {
		return from.Format("Jan 2, 2006") + " – " + to.Format("Jan 2, 2006")
	}
	return DayLabel(from) + " – " + DayLabel(to)
}

func weekdayLabel(t time.Time) string { return t.Format("Mon") + ", " + DayLabel(t) }

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// maxBuckets bounds a bucket grid, whatever window a caller passes: one bucket per day of the
// longest custom range.
const maxBuckets = maxCustomDays + 1

// dayStart is the first instant of the calendar day y-m-d in loc (d may be out of range, as in
// time.Date): the earliest instant at which loc's clock shows that date or a later one. That is
// local midnight, except where the zone has none that day: a clock that jumps from 00:00 to
// 01:00 (America/Santiago, America/Havana, Atlantic/Azores) starts the day at 01:00, and a day
// the zone skips whole (Pacific/Apia, 30 Dec 2011) starts with the next one. Where midnight
// comes twice it is the first one. So for any instant x, the start of x's own date is never
// after x, and the start of an existing day is always before the start of the next.
//
// time.Date cannot do this: for a midnight that does not exist it answers 23:00 of the day
// before, so "the day after d" computed from it was d again and day loops never ended.
func dayStart(y int, m time.Month, d int, loc *time.Location) time.Time {
	// wall is the day's midnight read on a clock with no offset, in unix seconds. A clock at
	// offset off shows it at the instant wall-off, and every instant from then on, until the
	// offset changes, belongs to the day or a later one.
	wall := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()
	offset := func(sec int64) int64 {
		_, off := time.Unix(sec, 0).In(loc).Zone()
		return int64(off)
	}
	// No offset in the zone database reaches 16 h, so the day begins between wall-reach and
	// wall+reach. The offset is read at both ends and in the middle. Only offsets are asked of
	// the zone: Time.ZoneBounds is not exact past a zone file's last listed change. The closest
	// two changes of any zone are a week apart, so each half holds one change at most, and equal
	// offsets at its ends mean it holds none (TestZoneDatabaseFitsDayStart checks both facts).
	const reach = 26 * 3600
	at := [3]int64{wall - reach, wall, wall + reach}
	off := [3]int64{offset(at[0]), offset(at[1]), offset(at[2])}
	if off[0] == off[1] && off[1] == off[2] {
		return time.Unix(wall-off[0], 0).In(loc) // the usual day: one offset all around midnight
	}
	// The clock changes near this midnight. Take the stretches of one offset in order; the day
	// starts in the first one whose clock reaches midnight before the stretch ends.
	from := at[0]
	for i := range 2 {
		if off[i] == off[i+1] {
			continue
		}
		// Bisect for the change: lo keeps the old offset, hi the new one. 17 steps.
		lo, hi := at[i], at[i+1]
		for hi-lo > 1 {
			if mid := lo + (hi-lo)/2; offset(mid) == off[i] {
				lo = mid
			} else {
				hi = mid
			}
		}
		if first := max(from, wall-off[i]); first < hi {
			return time.Unix(first, 0).In(loc)
		}
		from = hi // midnight is not reached before the change: go on with the next stretch
	}
	return time.Unix(max(from, wall-off[2]), 0).In(loc)
}

// dayAt returns the start of t's calendar day shifted by n days (see dayStart).
func dayAt(t time.Time, n int) time.Time {
	return dayStart(t.Year(), t.Month(), t.Day()+n, t.Location())
}

// DayAt is dayAt for other packages: days that follow each other in any zone, which time.Date
// does not give where a day has no midnight.
func DayAt(t time.Time, n int) time.Time { return dayAt(t, n) }

// clockOn returns day d at the wall-clock time of c.
func clockOn(d, c time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), c.Hour(), c.Minute(), c.Second(), c.Nanosecond(), d.Location())
}

func monthStart(t time.Time, n int) time.Time {
	return dayStart(t.Year(), t.Month()+time.Month(n), 1, t.Location())
}

// monthLen is the number of days in t's month.
func monthLen(t time.Time) int {
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// daysBetween counts the calendar days from a's to b's inclusive, 0 when b's is the earlier one.
// It is arithmetic on the two dates: it cannot loop, whatever the zone does.
func daysBetween(a, b time.Time) int {
	utc := func(t time.Time) int64 { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() }
	return int(max((utc(b)-utc(a))/86400+1, 0))
}

// parseDay reads YYYY-MM-DD as the start of that day in loc.
func parseDay(s string, loc *time.Location) (time.Time, bool) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, false
	}
	return dayStart(t.Year(), t.Month(), t.Day(), loc), true
}

// endMs is the last millisecond of day d.
func endMs(d time.Time) int64 { return dayAt(d, 1).UnixMilli() - 1 }

// ResolveWindow turns a range key and a comparison key into a Window in loc (plan §0.3).
// Single days compare with the day before; calendar presets compare one calendar step back;
// rolling windows compare with the same number of days just before; cmp=c:YYYY-MM-DD picks the
// comparison start (CmpInvalid says why when it cannot be used). A window that is still running
// (it ends today, so at now) is compared up to the same time of day: its last day is a part of a
// day, and so is the last day of the comparison. Whole days against a running one would show a
// fall every morning that shrinks until midnight.
// dataStart (unix ms, 0 = unknown) is the site's first event: windows are clamped to it.
func ResolveWindow(rangeKey, cmp string, now time.Time, loc *time.Location, dataStart int64) (Window, error) {
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)
	today := dayAt(now, 0)
	w := Window{Key: rangeKey, TZ: loc.String(), Bucket: "day"}

	var from, to time.Time // local midnights of the first and last day
	var pf, pt time.Time   // comparison days, when a calendar rule sets them
	why, clip := "", false // clip: the comparison ends at now's wall clock (set below for every running window)
	switch {
	case rangeKey == "today":
		from, to = today, today
	case rangeKey == "yesterday":
		from, to = dayAt(today, -1), dayAt(today, -1)
	case rangeKey == "wtd":
		from, to = dayAt(today, -((int(today.Weekday())+6)%7)), today
		pf, pt, why = dayAt(from, -7), dayAt(to, -7), "same days last week"
	case rangeKey == "mtd":
		from, to = monthStart(today, 0), today
		pf = monthStart(today, -1)
		pt, why = dayAt(pf, min(today.Day(), monthLen(pf))-1), "same days last month"
	case rangeKey == "lastmonth":
		from, to = monthStart(today, -1), dayAt(monthStart(today, 0), -1)
		pf, pt, why = monthStart(today, -2), dayAt(from, -1), "the month before"
	case rangeKey == "7d", rangeKey == "30d", rangeKey == "90d":
		var n int
		fmt.Sscanf(rangeKey, "%dd", &n)
		from, to = dayAt(today, -(n-1)), today
	case rangeKey == "12mo":
		from, to = dayAt(today, -364), today
	case strings.HasPrefix(rangeKey, "d:"):
		if d, ok := parseDay(rangeKey[2:], loc); ok && !d.After(today) {
			from, to = d, d
			w.Label = weekdayLabel(d)
		}
	case strings.HasPrefix(rangeKey, "c:"):
		a, b, ok := strings.Cut(rangeKey[2:], "~")
		da, okA := parseDay(a, loc)
		db, okB := parseDay(b, loc)
		if ok && okA && okB {
			if db.Before(da) {
				da, db = db, da
			}
			if db.After(today) {
				db = today
			}
			if !da.After(db) && daysBetween(da, db) <= maxCustomDays {
				from, to = da, db
				w.Label = RangeLabel(da, db)
				if sameDay(da, db) {
					w.Label = weekdayLabel(da)
				}
			}
		}
	}
	if from.IsZero() {
		if rangeKey != "" {
			w.Invalid = rangeKey
		}
		w.Key, from, to = "30d", dayAt(today, -29), today
	}
	if w.Label == "" {
		w.Label = rangeLabels[w.Key]
	}
	if dataStart > 0 {
		if ds := dayAt(time.UnixMilli(dataStart).In(loc), 0); from.Before(ds) && !ds.After(to) {
			w.Clamped, from = true, ds
			if !pf.IsZero() { // a calendar comparison is no longer "the same days"
				pf, pt = time.Time{}, time.Time{}
			}
		}
	}
	single := sameDay(from, to)
	running := sameDay(to, today)
	if single {
		w.Bucket = "hour"
	}
	w.Elapsed = running // the window is still running: its last bucket ends at now
	clip = running      // so its comparison ends at the same time of day, whatever rule picks the days
	sameHours := single && running
	w.From = from.UnixMilli()
	w.To = endMs(to)
	if running {
		w.To = now.UnixMilli()
	}
	n := daysBetween(from, to)
	if pf.IsZero() {
		pf, pt = dayAt(from, -n), dayAt(from, -1)
		switch {
		case sameHours:
			why = "same hours yesterday"
		case single:
			why = "the day before"
		default:
			why = fmt.Sprintf("the previous %d days", n)
		}
	}

	custom := false
	d, chosen, reason := customCmp(cmp, loc)
	if latest := dayAt(today, -(n - 1)); chosen && d.After(latest) {
		chosen, reason = false, fmt.Sprintf("a comparison of %d days must start on or before %s to end by today", n, latest.Format(time.DateOnly))
	}
	w.CmpInvalid = reason
	if chosen {
		chose := "the period you chose"
		if dataStart > 0 {
			// Not when the window itself starts on that day: it would be compared with itself.
			if ds := dayAt(time.UnixMilli(dataStart).In(loc), 0); d.Before(ds) && ds.Before(from) {
				d, chose = ds, "the first days with data"
			}
		}
		if !sameDay(d, pf) {
			custom, pf, pt, why = true, d, dayAt(d, n-1), chose
		}
	}
	w.Basis.Custom = custom
	w.LastBucket = lastBucket(w, now, loc)

	if cmp == "none" {
		w.Basis = Basis{Text: "no comparison", Short: "no comparison", None: true}
		return w, nil
	}
	prevTo := endMs(pt)
	if clip {
		// Never before the day begins: now's wall clock may not exist on a day that starts late.
		prevTo = max(clockOn(pt, now).UnixMilli(), pt.UnixMilli())
	}
	pfMs := pf.UnixMilli()
	if b, ok := noEarlier(pfMs, prevTo, dataStart, custom, loc); ok {
		w.Basis = b
		return w, nil
	}
	w.PrevFrom, w.PrevTo = &pfMs, &prevTo
	w.Basis.Dates = RangeLabel(pf, pt)
	w.Basis.Why = why
	w.Basis.Text = "vs " + w.Basis.Dates
	if single {
		w.Basis.Text = "vs " + weekdayLabel(pf)
	}
	if clip {
		w.Basis.Text += " up to " + now.Format("15:04")
	}
	w.Basis.Text += " (" + why + ")"
	switch {
	case custom:
		w.Basis.Short = w.Basis.Dates
	case single && clip:
		w.Basis.Short = "same hours yesterday"
	case single:
		w.Basis.Short = "day before"
	case w.Key == "wtd" || w.Key == "mtd":
		w.Basis.Short = why
	case w.Key == "lastmonth":
		w.Basis.Short = pf.Format("January")
	default:
		w.Basis.Short = fmt.Sprintf("prev. %d days", n)
	}
	return w, nil
}

// noEarlier is the basis of a window whose comparison [from, to] has no data, or none for more than
// a tenth of it: against the first two days of a site, a whole week shows a growth that never was.
// A period that the user chose may begin on the day the data starts, at whatever hour.
func noEarlier(from, to, dataStart int64, custom bool, loc *time.Location) (Basis, bool) {
	if dataStart <= 0 {
		return Basis{}, false
	}
	start := time.UnixMilli(dataStart).In(loc)
	first := dataStart
	if custom {
		first = dayAt(start, 0).UnixMilli()
	}
	if (first-from)*10 <= to-from {
		return Basis{}, false
	}
	ds := DayLabel(start)
	b := Basis{Text: "no data before " + ds + " to compare with", Short: "no earlier data", Dates: "before " + ds, None: true, Custom: custom}
	if to >= dataStart {
		b.Text = "the data starts on " + ds + ", too late to compare with " + RangeLabel(time.UnixMilli(from).In(loc), time.UnixMilli(to).In(loc))
	}
	return b, true
}

// RangeKeys names every range key, for the errors of the API and MCP.
const RangeKeys = "today, yesterday, wtd, mtd, lastmonth, 24h, 7d, 30d, 90d, 12mo, d:YYYY-MM-DD or c:YYYY-MM-DD~YYYY-MM-DD"

// maxExactSpan caps an exact range (ms) so series bucketing stays bounded.
const maxExactSpan = 400 * 24 * 60 * 60 * 1000

// firstMs is 2000-01-01 (unix ms). No event is older, and a time given in seconds is before it.
const firstMs = 946_684_800_000

// CheckExact refuses an exact range that Trail cannot answer, or whose times are not in
// milliseconds: seconds lie in 1970, micro- and nanoseconds far in the future.
func CheckExact(from, to int64, now time.Time) error {
	switch {
	case from <= to && from >= 0 && (to < firstMs || from > now.Add(24*time.Hour).UnixMilli()): // a day for clocks that differ
		return fmt.Errorf("%w: bad range: from and to are unix times in milliseconds, and this range ends before 2000 or begins in the future", ErrBadRequest)
	case from < 0 || from > to || to-from > maxExactSpan:
		return fmt.Errorf("%w: bad range: need 0 <= from <= to in unix milliseconds and at most 400 days", ErrBadRequest)
	}
	return nil
}

// Refused is the reason why w is not the window that was asked for, or nil. The dashboard shows w
// anyway, with a notice; a script or an assistant would take its numbers for another period's.
func (w Window) Refused() error {
	switch {
	case w.Invalid != "":
		return fmt.Errorf("%w: bad range %q: want %s, not in the future and at most 3660 days", ErrBadRequest, w.Invalid, RangeKeys)
	case w.CmpInvalid != "":
		return fmt.Errorf("%w: %s", ErrBadRequest, w.CmpInvalid)
	}
	return nil
}

// LoadZone is the time zone a caller names. "Local" is Go's word for the server's own zone and no
// IANA name: it would answer in a zone the caller does not know.
func LoadZone(name string) (*time.Location, error) {
	loc, err := time.LoadLocation(name)
	if err != nil || name == "Local" || len(name) > 64 {
		return nil, fmt.Errorf("%w: bad tz %q: want an IANA name like Europe/Berlin", ErrBadRequest, name)
	}
	return loc, nil
}

// customCmp reads a comparison key: chosen says that it names a start day, d. reason is not empty
// when the key is none that Trail knows ("" is the same as prev).
func customCmp(cmp string, loc *time.Location) (d time.Time, chosen bool, reason string) {
	if c, ok := strings.CutPrefix(cmp, "c:"); ok {
		d, chosen = parseDay(c, loc)
	} else if cmp == "" || cmp == "prev" || cmp == "none" {
		return d, false, ""
	}
	if !chosen {
		reason = fmt.Sprintf("bad cmp %q: want prev, none or c:YYYY-MM-DD", cmp)
	}
	return d, chosen, reason
}

// DataStart is the site's first event (unix ms), 0 when it has none. min(ts) on the
// events_site_ts prefix is O(log n).
func DataStart(db DB, site string) (int64, error) {
	var ts sql.NullInt64
	if err := db.QueryRow(`SELECT min(ts) FROM events WHERE site_id=?`, site).Scan(&ts); err != nil {
		return 0, err
	}
	return ts.Int64, nil
}

// exactHourSpan is the longest exact window bucketed by hour (the legacyBuckets threshold).
const exactHourSpan = 48 * time.Hour

// ExactWindow builds the window of an exact {from,to} range (and the MCP/API "24h"): the
// times are kept as given, never rounded to days or clamped to dataStart. The comparison is
// the span just before from (same formula as prevParams), or cmp=c:YYYY-MM-DD, which starts
// that day at from's wall clock and must end before from (CmpInvalid otherwise). Windows up to 48 h bucket by hour.
func ExactWindow(from, to int64, cmp string, now time.Time, loc *time.Location, dataStart int64) Window {
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)
	f, t := time.UnixMilli(from).In(loc), time.UnixMilli(to).In(loc)
	fd, td := dayAt(f, 0), dayAt(t, 0)
	w := Window{
		Key: "c:" + fd.Format(time.DateOnly) + "~" + td.Format(time.DateOnly), Label: RangeLabel(fd, td),
		TZ: loc.String(), From: from, To: to, Bucket: "day", Elapsed: to >= now.UnixMilli(),
	}
	span := to - from
	hours := span <= exactHourSpan.Milliseconds()
	if hours {
		w.Bucket = "hour"
	}
	w.LastBucket = lastBucket(w, now, loc)
	if cmp == "none" {
		w.Basis = Basis{Text: "no comparison", Short: "no comparison", None: true}
		return w
	}
	pf, pt, custom := from-span, from-1, false
	d, chosen, reason := customCmp(cmp, loc)
	w.CmpInvalid = reason
	if chosen {
		if cf := clockOn(d, f).UnixMilli(); cf+span-1 < from {
			pf, pt, custom = cf, cf+span-1, true
		} else {
			w.CmpInvalid = "with exact times the comparison must end before the range begins: choose an earlier start"
		}
	}
	if b, ok := noEarlier(pf, pt, dataStart, custom, loc); ok {
		w.Basis = b
		return w
	}
	w.PrevFrom, w.PrevTo = &pf, &pt
	pfd, ptd := dayAt(time.UnixMilli(pf).In(loc), 0), dayAt(time.UnixMilli(pt).In(loc), 0)
	w.Basis.Dates, w.Basis.Custom = RangeLabel(pfd, ptd), custom
	var n int
	var unit string
	if hours {
		n, unit = int(math.Round(float64(span)/float64(time.Hour/time.Millisecond))), "hours"
	} else {
		n, unit = int(math.Round(float64(span)/float64(24*time.Hour/time.Millisecond))), "days"
	}
	w.Basis.Why = fmt.Sprintf("the previous %d %s", n, unit)
	w.Basis.Short = fmt.Sprintf("prev. %d %s", n, unit)
	if custom {
		w.Basis.Why, w.Basis.Short = "the period you chose", w.Basis.Dates
	}
	w.Basis.Text = "vs " + w.Basis.Dates + " (" + w.Basis.Why + ")"
	return w
}

// lastBucket is the index of the bucket holding now (or the last bucket of a past window).
func lastBucket(w Window, now time.Time, loc *time.Location) int {
	starts := BucketStarts(w, loc)
	nowMs := now.UnixMilli()
	for i := len(starts) - 1; i >= 0; i-- {
		if starts[i] <= nowMs {
			return i
		}
	}
	return 0
}

// BucketStarts lists the start (unix ms) of every bucket of w in loc: each hour of a
// one-day window (23 or 25 on DST days), each starting when the clock shows a full hour, or each
// calendar day. Never fixed 24 h steps.
func BucketStarts(w Window, loc *time.Location) []int64 {
	return bucketStarts(w.From, w.To, w.Bucket, loc)
}

// bucketStarts is BucketStarts for any range. A day that the zone skips whole keeps its bucket (it
// starts where the next day does and stays empty), so there is always one bucket per calendar
// day. The grid is cut at maxBuckets.
func bucketStarts(fromMs, toMs int64, bucket string, loc *time.Location) []int64 {
	if loc == nil {
		loc = time.UTC
	}
	f := time.UnixMilli(fromMs).In(loc)
	last := time.UnixMilli(toMs).In(loc)
	out := []int64{}
	if bucket == "hour" {
		// Start on the local hour holding from (an exact window need not begin at midnight), by
		// arithmetic on the offset in force: time.Date may pick the other of two repeated hours.
		const hourMs = int64(time.Hour / time.Millisecond)
		// past is how far the clock at instant ms is past the hour.
		past := func(ms int64) int64 {
			_, off := time.UnixMilli(ms).In(loc).Zone()
			return (((ms + int64(off)*1000) % hourMs) + hourMs) % hourMs
		}
		end := dayAt(last, 1).UnixMilli()
		for t := fromMs - past(fromMs); t < end && len(out) < maxBuckets; {
			out = append(out, t)
			// The next bucket starts when the clock next shows a full hour: 60 minutes on, or, where
			// the clocks moved by part of an hour in between (Australia/Lord_Howe, by 30 minutes),
			// as much later as it takes. That one bucket is longer; none starts at half past.
			t += hourMs
			if p := past(t); p != 0 {
				t += hourMs - p
			}
		}
		return out
	}
	for i, n := 0, min(daysBetween(f, last), maxBuckets); i < n; i++ {
		out = append(out, dayAt(f, i).UnixMilli())
	}
	return out
}
