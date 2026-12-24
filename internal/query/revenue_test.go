package query

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"trail/internal/store"
)

func buy(anon, sess string, amount, currency string, ts int64) store.Event {
	return ev(anon, sess, "Purchase", `{"amount":`+amount+`,"currency":"`+currency+`","plan":"pro"}`, ts)
}

func landing(anon, sess, path, ref string, ts int64) store.Event {
	e := pv(anon, sess, path, ts)
	e.RefHost = ref
	return e
}

// thirtyDays is a 30-day window ending at t0+day with the previous 30 days as comparison.
func thirtyDays() Params {
	to := t0 + day
	from := to - 30*day + 1
	return b3Win(from, to, from-30*day, from-1)
}

func TestRevenueFirstTouchBySource(t *testing.T) {
	db := fixture(t,
		landing("A", "a1", "/", "www.google.com", t0-60*day), // first touch, long before the window
		landing("A", "a2", "/blog", "x.com", t0),
		buy("A", "a2", "49", "USD", t0+minute),
		landing("B", "b1", "/", "x.com", t0),
		buy("B", "b1", "19", "USD", t0+minute),
	)
	rows, err := RevenueBreakdown(db, thirtyDays(), "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Key != "Google" || rows[0].RevenueMinor != 4900 || rows[1].Key != "X" || rows[1].RevenueMinor != 1900 {
		t.Fatalf("rows %+v", rows)
	}
	r, err := Revenue(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if r.Purchases[0].VisitsBefore != 0 || r.Purchases[1].VisitsBefore != 1 || r.Purchases[1].Person != "A" {
		t.Fatalf("visitsBefore %+v", r.Purchases)
	}
}

func TestRevenueZeroIsNoPurchases(t *testing.T) {
	db := fixture(t, pv("A", "a1", "/", t0))
	from := time.Date(2026, 11, 19, 0, 0, 0, 0, ist).UnixMilli()
	p := b3Win(from, from+day-1, from-day, from-1)
	p.Win.Bucket = "hour"
	p.Now = time.UnixMilli(t0 + 5*minute)
	r, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if r.Cur.NetMinor != 0 || r.Cur.Purchases != 0 || r.Cur.AovMinor != 0 || r.Currency != "USD" || r.Purchases == nil {
		t.Fatalf("got %+v", r)
	}
	if len(r.Series) != 24 || r.Series[10].V == nil || *r.Series[10].V != 0 || r.Series[11].V != nil {
		t.Fatalf("series %+v", r.Series)
	}
	if r.Prev == nil || r.Prev.NetMinor != 0 {
		t.Fatalf("prev %+v", r.Prev)
	}
}

func TestRevenueBreakdownSumsToNet(t *testing.T) {
	db := fixture(t,
		landing("A", "a1", "/", "google.com", t0), buy("A", "a1", "49", "USD", t0+minute),
		landing("B", "b1", "/docs", "", t0), buy("B", "b1", "19", "USD", t0+minute), buy("B", "b1", "19.99", "USD", t0+2*minute),
		landing("C", "c1", "/", "news.ycombinator.com", t0), buy("C", "c1", "10", "EUR", t0+minute),
	)
	p := thirtyDays()
	r, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if r.Cur.NetMinor != 8799 || r.Cur.Purchases != 3 || r.Cur.Buyers != 2 || r.Cur.AovMinor != 2933 {
		t.Fatalf("cur %+v", r.Cur)
	}
	for _, dim := range []string{"source", "channel", "campaign", "entry", "country", "device"} {
		rows, err := RevenueBreakdown(db, p, dim)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		var share float64
		for _, row := range rows {
			sum += row.RevenueMinor
			share += row.Share
		}
		if sum != r.Cur.NetMinor || share < 0.999 || share > 1.001 {
			t.Fatalf("%s: sum %d share %v rows %+v", dim, sum, share, rows)
		}
	}
	if _, err := RevenueBreakdown(db, p, "path"); !errors.Is(err, ErrBadDim) {
		t.Fatalf("bad dim: %v", err)
	}
}

func TestRevenueMixedCurrency(t *testing.T) {
	db := fixture(t,
		buy("A", "a1", "19", "usd", t0), buy("B", "b1", "49", "", t0), // lower case and missing → USD
		buy("C", "c1", "10", "EUR", t0),
	)
	r, err := Revenue(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if r.Currency != "USD" || r.Cur.NetMinor != 6800 || r.Cur.Purchases != 2 || r.OtherCurrencyPurchases != 1 || len(r.Purchases) != 2 {
		t.Fatalf("got %+v", r)
	}
}

func TestRevenueNeedsSite(t *testing.T) {
	p := thirtyDays()
	p.Site = "all"
	if _, err := Revenue(nil, p); !errors.Is(err, ErrNeedSite) {
		t.Fatal(err)
	}
}

// The list of purchases stops at 100; the buckets still know how many there were (#474).
func TestRevenueSeriesCountsEveryPurchase(t *testing.T) {
	var evs []store.Event
	for d := 0; d < 26; d++ {
		for i := 0; i < 5; i++ {
			s := fmt.Sprintf("s%d-%d", d, i)
			evs = append(evs, landing(s, s, "/", "", t0-int64(d)*day), buy(s, s, "10", "USD", t0-int64(d)*day+int64(i)*minute))
		}
	}
	evs = append(evs, buy("s0-0", "s0-0", "10", "EUR", t0+hour)) // another currency is not counted
	r, err := Revenue(fixture(t, evs...), thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Purchases) != maxPurchases || r.Cur.Purchases != 130 {
		t.Fatalf("%d listed of %d", len(r.Purchases), r.Cur.Purchases)
	}
	sum := 0
	for i, pt := range r.Series {
		if pt.V == nil {
			if pt.N != nil {
				t.Errorf("bucket %d has not happened but counts %d", i, *pt.N)
			}
			continue
		}
		if pt.N == nil || float64(*pt.N)*1000 != *pt.V {
			t.Fatalf("bucket %d: %v purchases for %v", i, pt.N, *pt.V)
		}
		sum += *pt.N
	}
	if sum != 130 || r.PrevSeries[0].N == nil || *r.PrevSeries[0].N != 0 {
		t.Fatalf("sum %d, prev %+v", sum, r.PrevSeries[0])
	}
}

// The average order is rounded, not cut: $232 in 9 orders is $25.78.
func TestAverageOrderRounds(t *testing.T) {
	list := []sale{{person: "A", currency: "USD", amount: 23200 - 8*2500}}
	for i := 0; i < 8; i++ {
		list = append(list, sale{person: "A", currency: "USD", amount: 2500})
	}
	if m, _ := money(list, "USD"); m.Purchases != 9 || m.AovMinor != 2578 {
		t.Errorf("average of %d purchases = %d, want 2578 of 9", m.Purchases, m.AovMinor)
	}
}

// A refund is a Purchase with a negative amount. It lowers the revenue, and no screen counts it as a
// purchase or a buyer or lets it lower the average order.
func TestRefundIsNoPurchase(t *testing.T) {
	db := fixture(t,
		landing("A", "a1", "/", "x.com", t0), buy("A", "a1", "19", "USD", t0+minute), buy("A", "a1", "49.5", "USD", t0+2*minute),
		landing("B", "b1", "/", "x.com", t0), buy("B", "b1", "49.5", "USD", t0+minute),
		landing("C", "c1", "/", "x.com", t0), buy("C", "c1", "-19", "USD", t0+minute), buy("C", "c1", "-5", "EUR", t0+minute),
	)
	p := winParams(t, "7d", "prev")
	r, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Money{NetMinor: 9900, Purchases: 3, Refunds: 1, Buyers: 2, AovMinor: 3933}); r.Cur != want || r.OtherCurrencyPurchases != 0 || len(r.Purchases) != 4 {
		t.Errorf("revenue %+v, %d in other currencies, %d listed; want %+v, 0 and 4", r.Cur, r.OtherCurrencyPurchases, len(r.Purchases), want)
	}
	if st := mustStats(t, db, p); st.RevenueMinor != 9900 || st.Purchases != 3 || st.OtherCurrencyPurchases != 0 {
		t.Errorf("stats: %d in %d purchases, %d in other currencies", st.RevenueMinor, st.Purchases, st.OtherCurrencyPurchases)
	}
	rows, err := RevenueBreakdown(db, p, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].RevenueMinor != 9900 || rows[0].Purchases != 3 || rows[0].Buyers != 2 {
		t.Errorf("by source %+v", rows)
	}
	n := func(pts []Point) (n int) {
		for _, pt := range pts {
			if pt.N != nil {
				n += *pt.N
			}
		}
		return n
	}
	ser, err := Series(db, p, "revenue", false)
	if err != nil {
		t.Fatal(err)
	}
	if n(r.Series) != 3 || n(ser.Points) != 3 {
		t.Errorf("the charts count %d and %d purchases, want 3", n(r.Series), n(ser.Points))
	}
	// Two sales in EUR, one in USD and two USD refunds: most purchases are in EUR.
	db = fixture(t, buy("A", "a1", "10", "EUR", t0), buy("A", "a1", "11", "EUR", t0), buy("B", "b1", "12", "USD", t0),
		buy("B", "b1", "-12", "USD", t0+minute), buy("B", "b1", "-3", "USD", t0+minute))
	if c, err := SiteCurrency(db, "s"); err != nil || c != "EUR" {
		t.Errorf("site currency %q %v, want EUR", c, err)
	}
}
