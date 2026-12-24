package query

import (
	"context"
	"strings"
	"testing"
	"time"
)

// slowSQL counts for minutes when nothing stops it.
const slowSQL = `WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n<4000000000) `

// A statement that is running when its context ends is interrupted, whether the context was
// cancelled (the client went away) or its time ran out, and the pool stays usable (#254).
func TestBoundStopsARunningStatement(t *testing.T) {
	db := fixture(t)
	for name, mk := range map[string]func() (context.Context, context.CancelFunc){
		"cancel": func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(50*time.Millisecond, cancel)
			return ctx, cancel
		},
		"deadline": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 50*time.Millisecond)
		},
	} {
		for kind, run := range map[string]func(DB) error{
			"one row": func(d DB) error {
				var n int64
				return d.QueryRow(slowSQL + `SELECT count(*) FROM c`).Scan(&n)
			},
			"many rows": func(d DB) error {
				return scanTS(d, slowSQL+`SELECT n FROM c`, nil, func(int64) {})
			},
		} {
			ctx, cancel := mk()
			start := time.Now()
			err := run(Bound(ctx, db))
			took := time.Since(start)
			cancel()
			if err == nil || !Stopped(err) {
				t.Errorf("%s, %s: err = %v, want a stopped statement", name, kind, err)
			}
			if took > 20*time.Second {
				t.Errorf("%s, %s: returned after %v", name, kind, took)
			}
		}
	}
	var one int
	if err := db.QueryRow(`SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("the database is not usable after interrupted statements: %d, %v", one, err)
	}
}

// Every report stops with its context: with a context that has ended none of them answers, and
// each error is recognised as a stop, not as a fault of the database.
func TestEveryReportStopsWithItsContext(t *testing.T) {
	ts := at(2026, 11, 20, 9, 0)
	db := fixture(t, tagged("A", "sa", ts), purchase("A", "sa", ts+1, 19, ""), pv("B", "sb", "/", ts))
	if _, err := CreateGoal(db, "s", Goal{Name: "Buy", Kind: "event", Match: "Purchase"}); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateFunnel(db, "s", Funnel{Name: "f", WindowMs: 86400000, Steps: []FunnelStep{{Kind: "page", Match: "/"}, {Kind: "event", Match: "Purchase"}}}); err != nil {
		t.Fatal(err)
	}
	p := winParams(t, "7d", "prev")
	live := allReports(t, db, p)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	gone := allReports(t, Bound(ctx, db), p)
	if len(gone) < 40 {
		t.Fatalf("only %d reports ran", len(gone))
	}
	for name, v := range gone {
		if !strings.HasPrefix(v, "error: ") {
			t.Errorf("%s answered after its context ended: %.80s", name, v)
		} else if !strings.Contains(v, "context canceled") && !strings.Contains(v, "interrupted") && !strings.HasPrefix(live[name], "error: ") {
			t.Errorf("%s: %s", name, v)
		}
	}
	// The same errors, as the API sees them.
	for name, run := range map[string]func(DB) error{
		"stats":     func(d DB) error { _, err := Stats(d, p); return err },
		"series":    func(d DB) error { _, err := Series(d, p, "visitors", true); return err },
		"breakdown": func(d DB) error { _, err := Breakdown(d, p, "source", "", 10); return err },
		"sessions":  func(d DB) error { _, _, err := Sessions(d, p, ""); return err },
		"visitors":  func(d DB) error { _, _, err := Visitors(d, p, ""); return err },
		"changes":   func(d DB) error { _, err := Changes(d, p); return err },
		"heatmap":   func(d DB) error { _, err := Heatmap(d, p); return err },
		"revenue":   func(d DB) error { _, err := Revenue(d, p); return err },
		"campaigns": func(d DB) error { _, err := Campaigns(d, p); return err },
		"goals":     func(d DB) error { _, err := GoalReport(d, p); return err },
		"events":    func(d DB) error { _, err := EventCatalogue(d, p); return err },
		"live":      func(d DB) error { _, err := Live(d, p); return err },
		"journey":   func(d DB) error { _, err := Journey(d, "s", "A", nil); return err },
		"summary":   func(d DB) error { _, err := SitesSummary(d, p, []string{"s"}); return err },
		"crawlers":  func(d DB) error { _, err := Crawlers(d, p); return err },
		"agents":    func(d DB) error { _, err := Agents(d, p); return err },
		"ai":        func(d DB) error { _, err := AIVisibility(d, p); return err },
		"delivery":  func(d DB) error { _, err := Delivery(d, p); return err },
		"features":  func(d DB) error { _, err := SiteFeatures(d, "s"); return err },
	} {
		if err := run(Bound(ctx, db)); !Stopped(err) {
			t.Errorf("%s: err = %v, want one that Stopped recognises", name, err)
		}
	}
}
