package query

import (
	"database/sql"
	"strconv"
	"strings"
	"testing"

	"trail/internal/store"
)

// rawPurchase is a Purchase event whose props column holds props exactly as given.
func rawPurchase(anon, sess, props string, ts int64) store.Event {
	return store.Event{Type: "event", Name: "Purchase", AnonID: anon, SessionID: sess, TS: ts, Props: props}
}

// tagged is a landing pageview with UTM tags, so Campaigns and the source reports have rows.
func tagged(anon, sess string, ts int64) store.Event {
	e := pv(anon, sess, "/", ts)
	e.UTMSource, e.UTMMedium, e.UTMCampaign = "news", "email", "launch"
	return e
}

// noReportFails runs every report (people only and with agents, plain and filtered) and
// SiteFeatures. The race detector makes one round of the reports seconds long, so with it two of
// the twelve rounds run: a plain one by day, and one by hour with agents and a filter. On the
// code before #18 and #397 were fixed each round found the same failing reports as all twelve.
func noReportFails(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := SiteFeatures(db, "s"); err != nil {
		t.Errorf("SiteFeatures: %v", err)
	}
	for _, rk := range []string{"7d", "today"} {
		for _, actor := range []string{"", ActorAll} {
			for _, filters := range []map[string]string{nil, {"utm_source": "news"}, {"event": "Purchase"}} {
				plain := rk == "7d" && actor == "" && filters == nil
				if raceOn && !plain && !(rk == "today" && actor == ActorAll && filters["utm_source"] != "") {
					continue
				}
				p := winParams(t, rk, "prev")
				p.Actor, p.Filters = actor, filters
				for name, v := range allReports(t, db, p) {
					if name == "revenuebreakdown utm_campaign" {
						continue // allReports asks for a dim Revenue does not have; that error is the answer
					}
					if strings.HasPrefix(v, "error: ") {
						t.Errorf("%s (range %s, actor %q, filters %v): %s", name, rk, actor, filters, v)
					}
				}
			}
		}
	}
}

// A Purchase whose props are empty or not JSON (trail.track('Purchase'), a data-trail="Purchase"
// click, or an old row) must not fail any report (#18). It is not a purchase: it has no amount.
func TestPurchaseWithoutPropsFailsNoReport(t *testing.T) {
	ts := at(2026, 11, 20, 9, 0)
	bot := rawPurchase("X", "sx", "", ts)
	bot.IsBot, bot.Env = true, "preview"
	db := fixture(t,
		tagged("A", "sa", ts), rawPurchase("A", "sa", "", ts+1),
		tagged("B", "sb", ts), rawPurchase("B", "sb", "not json", ts+1), rawPurchase("B", "sb", `{"amount":`, ts+2),
		tagged("D", "sd", ts), purchase("D", "sd", ts+1, 19, "EUR"),
		bot,
	)
	noReportFails(t, db)

	// The one purchase with an amount decides the currency and the totals, on every screen alike.
	p := winParams(t, "7d", "prev")
	st := mustStats(t, db, p)
	if st.Totals.RevenueMinor != 1900 {
		t.Errorf("stats revenue = %d, want 1900", st.Totals.RevenueMinor)
	}
	rv, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if rv.Currency != "EUR" || rv.Cur.NetMinor != 1900 {
		t.Errorf("revenue = %s %d, want EUR 1900", rv.Currency, rv.Cur.NetMinor)
	}
	if st.Totals.Purchases != 1 || rv.Cur.Purchases != 1 || rv.OtherCurrencyPurchases != 0 {
		t.Errorf("stats counts %d purchases, revenue %d and %d in another currency, want 1, 1 and 0", st.Totals.Purchases, rv.Cur.Purchases, rv.OtherCurrencyPurchases)
	}
	f, err := SiteFeatures(db, "s")
	if err != nil {
		t.Fatal(err)
	}
	if !f.Revenue || f.Currency != "EUR" {
		t.Errorf("features = %+v, want revenue in EUR", f)
	}
}

// A site whose only Purchase events carry no props has no revenue screen, and nothing fails.
func TestOnlyPropslessPurchases(t *testing.T) {
	ts := at(2026, 11, 20, 9, 0)
	db := fixture(t, tagged("A", "sa", ts), rawPurchase("A", "sa", "", ts+1))
	noReportFails(t, db)
	f, err := SiteFeatures(db, "s")
	if err != nil {
		t.Fatal(err)
	}
	if f.Revenue {
		t.Error("features.revenue = true for a site with no purchase that has an amount")
	}
	if st := mustStats(t, db, winParams(t, "7d", "prev")); st.Totals.Purchases != 0 || st.Totals.RevenueMinor != 0 {
		t.Errorf("stats = %d purchases, %d revenue, want 0 and 0", st.Totals.Purchases, st.Totals.RevenueMinor)
	}
}

// Amounts that are huge, negative and huge, not a number, or not there must not fail any report
// (#397): each purchase is clamped to plus or minus 1e13 minor units.
func TestPurchaseExtremeAmountsFailNoReport(t *testing.T) {
	ts := at(2026, 11, 20, 9, 0)
	db := fixture(t,
		tagged("A", "sa", ts), rawPurchase("A", "sa", `{"amount":1e30}`, ts+1), rawPurchase("A", "sa", `{"amount":1e30}`, ts+2),
		tagged("B", "sb", ts), rawPurchase("B", "sb", `{"amount":1e400}`, ts+1), rawPurchase("B", "sb", `{"amount":99999999999999999999999999}`, ts+2),
		tagged("C", "sc", ts), rawPurchase("C", "sc", `{"amount":"abc"}`, ts+1), rawPurchase("C", "sc", `{"amount":true}`, ts+2),
		rawPurchase("C", "sc", `{"amount":null}`, ts+3), rawPurchase("C", "sc", `{"plan":"pro"}`, ts+4),
		rawPurchase("C", "sc", `{"amount":"","currency":""}`, ts+5), rawPurchase("C", "sc", `{"amount":"12.5"}`, ts+6),
		tagged("D", "sd", ts), rawPurchase("D", "sd", `{"amount":-1e30,"currency":"EUR"}`, ts+1), rawPurchase("D", "sd", `{"amount":-1e30,"currency":"EUR"}`, ts+2),
		rawPurchase("D", "sd", `{"amount":1,"currency":5}`, ts+3), rawPurchase("D", "sd", `{"amount":1,"currency":true}`, ts+4),
		// Valid JSON that is not an object (ingest never stores one): no amount, so 0.
		tagged("E", "se", ts), rawPurchase("E", "se", `[1,2]`, ts+1), rawPurchase("E", "se", `5`, ts+2),
	)
	noReportFails(t, db)

	const lim = int64(1e13)
	p := winParams(t, "7d", "prev")
	// USD: four clamped purchases, "abc", null, missing and "" as 0, true as 1, "12.5" as 12.5.
	want := 4*lim + 100 + 1250
	if st := mustStats(t, db, p); st.Totals.RevenueMinor != want || st.Totals.Purchases != 12 {
		t.Errorf("stats = %d over %d purchases, want %d over 12", st.Totals.RevenueMinor, st.Totals.Purchases, want)
	}
	ss, _, err := Sessions(db, p, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ss {
		if s.SessionID == "sa" && s.RevenueMinor != 2*lim {
			t.Errorf("session sa revenue = %d, want %d", s.RevenueMinor, 2*lim)
		}
	}
	p.Filters = map[string]string{"utm_source": "news"}
	rv, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if rv.Cur.NetMinor != want {
		t.Errorf("revenue = %d, want %d", rv.Cur.NetMinor, want)
	}
	// The refunds are clamped on the negative side too.
	var eur int64
	if err := db.QueryRow(`SELECT sum(` + amountMinorExpr + `) FROM events WHERE ` + purchaseWhere + ` AND ` + currencyExpr + `='EUR'`).Scan(&eur); err != nil {
		t.Fatal(err)
	}
	if eur != -2*lim {
		t.Errorf("EUR sum = %d, want %d", eur, -2*lim)
	}
}

// sumMinor must not fail where sum() does: past 2^63, which a million purchases at the clamp
// reach. Two amounts of 9e18 get there as well, without a million rows.
func TestSumMinorNeverOverflows(t *testing.T) {
	db := fixture(t)
	gen := func(agg, val string, n int) string {
		return `WITH RECURSIVE g(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM g WHERE n<` + strconv.Itoa(n) + `)
SELECT ` + agg + ` FROM (SELECT ` + val + ` AS v FROM g)`
	}
	var got int64
	if err := db.QueryRow(gen("sum(v)", "CAST(9e18 AS INTEGER)", 2)).Scan(&got); err == nil || !strings.Contains(err.Error(), "integer overflow") {
		t.Fatalf("sum() = %d, %v; the test data no longer overflows", got, err)
	}
	for _, tt := range []struct {
		val  string
		n    int
		want int64
	}{
		{"CAST(9e18 AS INTEGER)", 2, 9e18},
		{"CAST(-9e18 AS INTEGER)", 2, -9e18},
		{"n", 1000, 500500},
		{"1999", 3, 5997},
		{"NULL", 3, 0},
		{"n", 0, 1}, // the generator's first row
	} {
		if err := db.QueryRow(gen(sumMinor("v"), tt.val, tt.n)).Scan(&got); err != nil {
			t.Fatalf("sumMinor over %d of %s: %v", tt.n, tt.val, err)
		}
		if got != tt.want {
			t.Errorf("sumMinor over %d of %s = %d, want %d", tt.n, tt.val, got, tt.want)
		}
	}
	if err := db.QueryRow(`SELECT ` + sumMinor("ts") + ` FROM events WHERE 0`).Scan(&got); err != nil || got != 0 {
		t.Errorf("sumMinor over no rows = %d, %v, want 0", got, err)
	}
}
