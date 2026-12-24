package query

import (
	"testing"

	"trail/internal/store"
)

// A session straddling the window start leaves an engage-only person inside the window; that
// person is not a visitor, so every goal rate must ignore them (folded or not).
func TestGoalRatesIgnoreEngageOnlyPeople(t *testing.T) {
	db := fixture(t,
		pv("x", "sx", "/", t0-2*minute),
		engage("x", "sx", t0+minute, 4000), // in the window, its pageview is not
		pv("y", "sy", "/", t0+2*minute),
		ev("y", "sy", "Signup", ``, t0+3*minute),
	)
	g := mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	p := b3Win(t0, t0+hour-1, 0, 0)
	p.Win.Bucket = "hour"
	if n, err := allVisitors(db, p); err != nil || n != 1 {
		t.Fatalf("allVisitors %d %v, want 1", n, err)
	}
	rep, err := GoalReport(db, p)
	if err != nil || len(rep) != 1 || rep[0].Rate != 1 {
		t.Fatalf("goal report %+v %v, want rate 1", rep, err)
	}
	d, err := GoalDetail(db, p, g.ID)
	if err != nil || d.Cur.Rate != 1 {
		t.Fatalf("goal detail %+v %v, want rate 1", d.Cur, err)
	}
	s, err := Series(db, p, "conversion", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range s.Points {
		if pt.V != nil && *pt.V != 0 && *pt.V != 1 {
			t.Fatalf("series conversion %v, want 0 or 1", *pt.V)
		}
	}
}

// A converter with no pageview in the window (x2) is not a visitor, so it must not count in any
// converter numerator: rates stay at or below 1.
func TestGoalRatesIgnoreConvertersWithoutPageview(t *testing.T) {
	db := fixture(t,
		pv("x", "sx", "/", t0-2*minute),
		ev("x", "sx", "Signup", ``, t0+minute),
		ev("x2", "sx2", "Signup", ``, t0+minute),
		pv("y", "sy", "/", t0+2*minute),
	)
	g := goalOf(t, db, "Signup", "event", "Signup")
	p := b3Win(t0, t0+hour-1, 0, 0)
	p.Win.Bucket = "hour"
	rep, err := GoalReport(db, p)
	if err != nil || len(rep) != 1 || rep[0].Rate > 1 {
		t.Fatalf("goal report %+v %v, want rate <= 1", rep, err)
	}
	d, err := GoalDetail(db, p, g.ID)
	if err != nil || d.Cur.Rate > 1 || d.Cur.Visitors > 1 {
		t.Fatalf("goal detail %+v %v, want rate <= 1", d.Cur, err)
	}
	st := mustStats(t, db, p)
	if st.ConvRate > 1 || st.ConvVisitors > st.BaseVisitors {
		t.Fatalf("stats %+v, want convRate <= 1", st)
	}
	s, err := Series(db, p, "conversion", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range s.Points {
		if pt.V != nil && *pt.V > 1 {
			t.Fatalf("series conversion %v, want <= 1", *pt.V)
		}
	}
}

// One goal, one set of numbers on every screen (#24). A converts today in a tab opened yesterday,
// B views a page and converts today, C only views a page; the range is today. Conversions are
// hits (2); converters are people with a pageview in the range who hit the goal (1 of 2 visitors).
// The goal's own page said 1 conversion where the list said 2, the Goals panel said 2 visitors
// where the list said 1, the goal's chart added up to 2 converters, and the one source converted
// at 66.7% where the site converted at 50%.
func TestGoalNumbersAgreeEverywhere(t *testing.T) {
	utm := func(e store.Event) store.Event { e.UTMSource, e.UTMCampaign = "news", "launch"; return e }
	db := fixture(t,
		utm(pv("A", "sa", "/", t0-day)), ev("A", "sa", "Signup", ``, t0+minute),
		utm(pv("B", "sb", "/", t0)), ev("B", "sb", "Signup", ``, t0+minute),
		utm(pv("C", "sc", "/", t0)),
	)
	g := goalOf(t, db, "Signup", "event", "Signup")
	p := b3Win(t0-hour, t0+hour, t0-day-hour, t0-day+hour)
	p.Win.Bucket = "hour"

	// The rule, straight from the table.
	var hits, converters, visitors int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM events WHERE type='event' AND name='Signup' AND ts BETWEEN ?1 AND ?2),
  (SELECT count(DISTINCT anon_id) FROM events WHERE type='event' AND name='Signup' AND ts BETWEEN ?1 AND ?2
     AND anon_id IN (SELECT anon_id FROM events WHERE type='pageview' AND ts BETWEEN ?1 AND ?2)),
  (SELECT count(DISTINCT anon_id) FROM events WHERE type='pageview' AND ts BETWEEN ?1 AND ?2)`, p.From, p.To).Scan(&hits, &converters, &visitors); err != nil {
		t.Fatal(err)
	}
	if hits != 2 || converters != 1 || visitors != 2 {
		t.Fatalf("direct SQL: %d hits, %d converters, %d visitors", hits, converters, visitors)
	}
	want := GoalStats{Conversions: hits, Visitors: converters, Rate: float64(converters) / float64(visitors), Base: visitors}

	rep, err := GoalReport(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if got := (GoalStats{rep[0].Conversions, rep[0].Visitors, rep[0].Rate, rep[0].Base}); got != want {
		t.Errorf("goals list %+v, want %+v", got, want)
	}
	d, err := GoalDetail(db, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cur != want {
		t.Errorf("goal detail %+v, want %+v", d.Cur, want)
	}
	// The same rule for the comparison period: seen from tomorrow, today is prev.
	next := b3Win(t0+day-hour, t0+day+hour, p.From, p.To)
	next.Win.Bucket = "hour"
	if dn, err := GoalDetail(db, next, g.ID); err != nil || dn.Prev == nil || *dn.Prev != want {
		t.Errorf("goal detail prev %+v %v, want %+v", dn.Prev, err, want)
	}
	chart := 0.0
	for _, pt := range d.Series {
		if pt.V != nil {
			chart += *pt.V
		}
	}
	if int(chart) != converters {
		t.Errorf("goal chart adds up to %v converters, the headline says %d", chart, converters)
	}
	st := mustStats(t, db, p)
	if st.Conversions != hits || st.ConvVisitors != converters || st.ConvRate != want.Rate {
		t.Errorf("stats: %d conversions, %d converters, rate %v; want %+v", st.Conversions, st.ConvVisitors, st.ConvRate, want)
	}
	panel, err := Breakdown(db, p, "goal", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(panel) != 1 || panel[0].Visitors != converters || panel[0].Total != hits {
		t.Errorf("goals panel %+v, want %d visitors and %d conversions", panel, converters, hits)
	}
	// A source's rate cannot be above the site's when the site has one source.
	for _, dim := range []string{"source", "utm_campaign", "entry", "country"} {
		rows, err := Breakdown(db, p, dim, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].ConvRate == nil || *rows[0].ConvRate != want.Rate {
			t.Errorf("%s breakdown %+v, want one row converting at %v", dim, rows, want.Rate)
		}
	}
	camps, err := Campaigns(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(camps) != 1 || camps[0].ConvRate == nil || *camps[0].ConvRate != want.Rate {
		t.Errorf("campaigns %+v, want one converting at %v", camps, want.Rate)
	}
}

// Revenue is credited for every buyer, also one whose page was opened before the range: the
// first-touch columns of Acquisition must keep adding up to the Revenue screen's breakdown.
func TestFirstTouchRevenueKeepsBuyersWithoutAPageview(t *testing.T) {
	db := fixture(t,
		landing("A", "sa", "/", "www.google.com", t0-day), buy("A", "sa", "40", "USD", t0+minute),
		landing("B", "sb", "/", "www.google.com", t0), buy("B", "sb", "10", "USD", t0+minute),
	)
	goalOf(t, db, "Bought", "event", "Purchase")
	p := b3Win(t0-hour, t0+hour, 0, 0)
	rows, err := Breakdown(db, p, "source", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := RevenueBreakdown(db, p, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(rb) != 1 || *rows[0].RevenueMinor != 5000 || rb[0].RevenueMinor != 5000 {
		t.Fatalf("acquisition %+v, revenue screen %+v; want 5000 on both", rows, rb)
	}
	if *rows[0].ConvRate != 1 { // one visitor in the range, and that visitor bought
		t.Errorf("conversion rate %v, want 1", *rows[0].ConvRate)
	}
}
