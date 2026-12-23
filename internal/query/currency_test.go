package query

import (
	"database/sql"
	"testing"
	"time"

	"trail/internal/store"
)

// mixedShop is a site that sells mostly in USD and sometimes in EUR: three USD purchases eight
// days ago, one yesterday, and today two EUR 900 purchases from Germany and one USD 20.
func mixedShop(t *testing.T) *sql.DB {
	t.Helper()
	de := func(e store.Event) store.Event { e.Country = "DE"; return e }
	utm := func(e store.Event) store.Event { e.UTMSource, e.UTMCampaign = "news", "launch"; return e }
	return fixture(t,
		landing("a", "a1", "/", "www.google.com", t0-8*day), buy("a", "a1", "30", "USD", t0-8*day+minute),
		landing("b", "b1", "/", "www.google.com", t0-8*day), buy("b", "b1", "30", "USD", t0-8*day+minute),
		landing("c", "c1", "/", "www.google.com", t0-8*day), buy("c", "c1", "30", "USD", t0-8*day+minute),
		landing("d", "d1", "/", "x.com", t0-day-hour), buy("d", "d1", "50", "USD", t0-day-hour+minute),
		de(utm(landing("e", "e1", "/", "x.com", t0-2*hour))), de(buy("e", "e1", "900", "EUR", t0-2*hour+minute)),
		de(utm(landing("f", "f1", "/", "x.com", t0-hour))), de(buy("f", "f1", "900", "EUR", t0-hour+minute)),
		utm(landing("g", "g1", "/", "x.com", t0-hour)), buy("g", "g1", "20", "USD", t0-hour+minute),
	)
}

// todayWin is the day of t0 up to t0, compared with the same hours of the day before.
func todayWin() Params {
	from := time.Date(2026, 11, 19, 0, 0, 0, 0, ist).UnixMilli()
	p := b3Win(from, t0, from-day, t0-day)
	p.Win.Bucket, p.Win.LastBucket = "hour", 10
	return p
}

// sqlRevenue adds up the purchases of one currency between from and to straight from the table.
func sqlRevenue(t *testing.T, db *sql.DB, currency string, from, to int64, extra string) (minor int64, n int) {
	t.Helper()
	err := db.QueryRow(`SELECT coalesce(sum(CAST(round(json_extract(props,'$.amount')*100) AS INTEGER)),0), count(*) FROM events
WHERE site_id='s' AND is_bot=0 AND type='event' AND name='Purchase' AND json_extract(props,'$.currency')=? AND ts BETWEEN ? AND ?`+extra,
		currency, from, to).Scan(&minor, &n)
	if err != nil {
		t.Fatal(err)
	}
	return minor, n
}

// The site has one currency: the one most of its purchases use, whatever the range or the filter.
// Before, each report took the most common currency of its own range and filter, so today's two
// EUR purchases were shown under the site's dollar sign and compared with yesterday's dollars.
func TestOneCurrencyInEveryReport(t *testing.T) {
	db := mixedShop(t)
	if c, err := SiteCurrency(db, "s"); err != nil || c != "USD" {
		t.Fatalf("site currency %q %v, want USD", c, err)
	}
	if f, err := SiteFeatures(db, "s"); err != nil || f.Currency != "USD" {
		t.Fatalf("features %+v %v", f, err)
	}
	p := todayWin()
	wantUSD, wantN := sqlRevenue(t, db, "USD", p.From, p.To, "")
	if wantUSD != 2000 || wantN != 1 {
		t.Fatalf("direct SQL: %d in %d purchases, want 2000 in 1", wantUSD, wantN)
	}

	st := mustStats(t, db, p)
	if st.Currency != "USD" || st.RevenueMinor != wantUSD || st.Purchases != wantN || st.OtherCurrencyPurchases != 2 {
		t.Errorf("stats: %s %d in %d purchases, %d in other currencies; want USD %d in %d, 2 others",
			st.Currency, st.RevenueMinor, st.Purchases, st.OtherCurrencyPurchases, wantUSD, wantN)
	}
	if st.Prev == nil || st.Prev.RevenueMinor != 5000 || st.Prev.OtherCurrencyPurchases != 0 {
		t.Errorf("stats prev: %+v, want 5000 in the same currency", st.Prev)
	}

	// A filter that leaves only EUR purchases does not change the currency: it leaves no revenue.
	fp := p
	fp.Filters = map[string]string{"country": "DE"}
	wantDE, _ := sqlRevenue(t, db, "USD", p.From, p.To, " AND country='DE'")
	if st := mustStats(t, db, fp); st.Currency != "USD" || st.RevenueMinor != wantDE || st.Purchases != 0 || st.OtherCurrencyPurchases != 2 {
		t.Errorf("stats, country DE: %s %d in %d purchases, %d others; want USD %d in 0, 2 others",
			st.Currency, st.RevenueMinor, st.Purchases, st.OtherCurrencyPurchases, wantDE)
	}

	// The chart: the revenue series and the per-bucket extras.
	for _, extras := range []bool{false, true} {
		se, err := Series(db, p, "revenue", extras)
		if err != nil {
			t.Fatal(err)
		}
		var sum, exSum float64
		for _, pt := range se.Points {
			if pt.V != nil {
				sum += *pt.V
			}
		}
		for _, x := range se.Extras {
			exSum += float64(x.RevenueMinor)
		}
		if se.Currency != "USD" || int64(sum) != wantUSD || extras && int64(exSum) != wantUSD {
			t.Errorf("series (extras %v): %s points %v extras %v, want USD %d", extras, se.Currency, sum, exSum, wantUSD)
		}
	}
	if se, err := Series(db, p, "visitors", false); err != nil || se.Currency != "" {
		t.Errorf("a series without money names no currency: %q %v", se.Currency, err)
	}

	// Acquisition: sources and campaigns.
	rows, err := Breakdown(db, p, "source", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Key != "X" || rows[0].RevenueMinor == nil || *rows[0].RevenueMinor != wantUSD {
		t.Errorf("source breakdown %+v, want X with %d", rows, wantUSD)
	}
	camps, err := Campaigns(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(camps) != 1 || camps[0].RevenueMinor != wantUSD {
		t.Errorf("campaigns %+v, want one with %d", camps, wantUSD)
	}

	// Sessions: an EUR session shows no revenue instead of 90000 under the dollar sign.
	ss, _, err := Sessions(db, p, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, s := range ss {
		got[s.SessionID] = s.RevenueMinor
	}
	if len(got) != 3 || got["e1"] != 0 || got["f1"] != 0 || got["g1"] != 2000 {
		t.Errorf("sessions revenue %v, want e1 0, f1 0, g1 2000", got)
	}

	// The Revenue screen and its breakdown use the same currency and count the rest.
	rv, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if rv.Currency != "USD" || rv.Cur.NetMinor != wantUSD || rv.OtherCurrencyPurchases != 2 || rv.Prev == nil || rv.Prev.NetMinor != 5000 {
		t.Errorf("revenue %s cur %+v prev %+v others %d", rv.Currency, rv.Cur, rv.Prev, rv.OtherCurrencyPurchases)
	}
	rb, err := RevenueBreakdown(db, p, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(rb) != 1 || rb[0].RevenueMinor != wantUSD {
		t.Errorf("revenue breakdown %+v, want one row with %d", rb, wantUSD)
	}

	// Goal detail names the currency of its revenue column.
	g := mustGoal(t, db, Goal{Name: "Bought", Kind: "event", Match: "Purchase"})
	gd, err := GoalDetail(db, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gd.Currency != "USD" || len(gd.Sources) != 1 || gd.Sources[0].RevenueMinor != wantUSD {
		t.Errorf("goal detail %s %+v, want USD and %d", gd.Currency, gd.Sources, wantUSD)
	}
}

// A longer range holds the shorter one, so its revenue cannot be smaller. Before, 7 days showed
// the two EUR purchases (180000) and 30 days the five USD ones (16000).
func TestRevenueGrowsWithTheRange(t *testing.T) {
	db := mixedShop(t)
	week := mustStats(t, db, b3Win(t0-7*day, t0, 0, 0))
	month := mustStats(t, db, b3Win(t0-30*day, t0, 0, 0))
	w, _ := sqlRevenue(t, db, "USD", t0-7*day, t0, "")
	m, _ := sqlRevenue(t, db, "USD", t0-30*day, t0, "")
	if week.RevenueMinor != w || month.RevenueMinor != m || week.RevenueMinor > month.RevenueMinor {
		t.Fatalf("7 days %d (SQL %d), 30 days %d (SQL %d)", week.RevenueMinor, w, month.RevenueMinor, m)
	}
}

// Bots and AI agents do not decide the currency, a site without purchases reports in USD, and two
// currencies with the same number of purchases resolve by code so the answer never flips.
func TestSiteCurrencyRule(t *testing.T) {
	bot := func(e store.Event) store.Event { e.IsBot = true; return e }
	db := fixture(t,
		buy("a", "a1", "5", "eur", t0),
		bot(buy("x", "x1", "5", "GBP", t0)), bot(buy("x", "x2", "5", "GBP", t0)),
		store.Event{SiteID: "tie", Type: "event", Name: "Purchase", AnonID: "a", SessionID: "a1", Props: `{"amount":1,"currency":"USD"}`, TS: t0},
		store.Event{SiteID: "tie", Type: "event", Name: "purchase", AnonID: "a", SessionID: "a1", Props: `{"amount":1,"currency":"EUR"}`, TS: t0},
		store.Event{SiteID: "none", Type: "event", Name: "Purchase", AnonID: "a", SessionID: "a1", TS: t0},
	)
	for site, want := range map[string]string{"s": "EUR", "tie": "EUR", "none": "USD", "empty": "USD"} {
		if c, err := SiteCurrency(db, site); err != nil || c != want {
			t.Errorf("site %s: currency %q %v, want %s", site, c, err, want)
		}
	}
}
