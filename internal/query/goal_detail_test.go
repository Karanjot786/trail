package query

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestGoalSourcesSumToConverters(t *testing.T) {
	db := fixture(t,
		landing("A", "a1", "/", "google.com", t0-40*day), // first touch before the window
		landing("A", "a2", "/docs", "x.com", t0), ev("A", "a2", "Signup", ``, t0+minute),
		landing("B", "b1", "/", "google.com", t0), ev("B", "b1", "Signup", ``, t0+minute), ev("B", "b1", "Signup", ``, t0+2*minute),
		landing("C", "c1", "/docs", "x.com", t0), ev("C", "c1", "Signup", ``, t0+minute),
		landing("D", "d1", "/", "google.com", t0), // no conversion
		landing("E", "e1", "/", "", t0-2*day), landing("E", "e2", "/", "", t0-day), landing("E", "e3", "/", "", t0),
		ev("E", "e3", "Signup", ``, t0+minute),
	)
	g := mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	p := thirtyDays()
	p.Filters = map[string]string{"goal": "1"} // ignored: a goal report never filters on a goal
	d, err := GoalDetail(db, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cur.Visitors != 4 || d.Cur.Conversions != 5 || d.Cur.Rate != 0.8 || d.Prev == nil {
		t.Fatalf("cur %+v prev %+v", d.Cur, d.Prev)
	}
	sum := 0
	for _, r := range d.Sources {
		sum += r.Converted
	}
	if sum != d.Cur.Visitors {
		t.Fatalf("sources %+v", d.Sources)
	}
	if d.Sources[0].Key != "Google" || d.Sources[0].Converted != 2 || d.Sources[0].Visitors != 3 || !d.Sources[0].LowBase {
		t.Fatalf("google %+v", d.Sources)
	}
	if len(d.Landings) != 2 || d.Landings[0].Key != "/" || d.Landings[0].Converted != 3 {
		t.Fatalf("landings %+v", d.Landings)
	}
	if d.ByVisit != (VisitSplit{First: 2, Second: 1, Later: 1}) {
		t.Fatalf("byVisit %+v", d.ByVisit)
	}
	var conv float64
	for _, pt := range d.Series {
		if pt.V != nil {
			conv += *pt.V
		}
	}
	if conv != 4 {
		t.Fatalf("series converters %v", conv)
	}
}

func TestGoalRevenueMatchesRevenueBreakdown(t *testing.T) {
	db := fixture(t,
		landing("A", "a1", "/", "google.com", t0-40*day),
		landing("A", "a2", "/", "x.com", t0), ev("A", "a2", "Signup", ``, t0+minute), buy("A", "a2", "49", "USD", t0+2*minute),
		landing("B", "b1", "/", "google.com", t0), ev("B", "b1", "Signup", ``, t0+minute), buy("B", "b1", "19", "USD", t0+2*minute),
		landing("C", "c1", "/", "x.com", t0), ev("C", "c1", "Signup", ``, t0+minute), buy("C", "c1", "19", "USD", t0+2*minute),
	)
	g := mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	d, err := GoalDetail(db, thirtyDays(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := RevenueBreakdown(db, thirtyDays(), "source")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{}
	for _, r := range rows {
		want[r.Key] = r.RevenueMinor
	}
	for _, s := range d.Sources {
		if s.RevenueMinor != want[s.Key] {
			t.Fatalf("%s: goal %d, revenue %d", s.Key, s.RevenueMinor, want[s.Key])
		}
	}
	if d.Sources[0].Key != "Google" || d.Sources[0].RevenueMinor != 6800 {
		t.Fatalf("sources %+v", d.Sources)
	}
}

func TestPathsCollapseAndEllipsis(t *testing.T) {
	db := fixture(t,
		// A: / → /docs → /docs → /pricing → Signup (repeat collapsed)
		landing("A", "a1", "/", "google.com", t0), pv("A", "a1", "/docs", t0+minute), pv("A", "a1", "/docs", t0+2*minute),
		pv("A", "a1", "/pricing", t0+3*minute), ev("A", "a1", "Signup", ``, t0+4*minute),
		// B: the same path
		landing("B", "b1", "/", "google.com", t0), pv("B", "b1", "/docs", t0+minute), pv("B", "b1", "/pricing", t0+3*minute),
		ev("B", "b1", "Signup", ``, t0+4*minute),
		// C: six pages → first 2, …, last 1; the page after the hit is ignored
		landing("C", "c1", "/a", "", t0), pv("C", "c1", "/b", t0+minute), pv("C", "c1", "/c", t0+2*minute),
		pv("C", "c1", "/d", t0+3*minute), pv("C", "c1", "/e", t0+4*minute), ev("C", "c1", "Signup", ``, t0+5*minute),
		pv("C", "c1", "/after", t0+6*minute),
	)
	g := mustGoal(t, db, Goal{Name: "Signed up", Kind: "event", Match: "Signup"})
	r, err := PathsToGoal(db, thirtyDays(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Converters != 3 || len(r.Rows) != 2 || r.Goal.ID != g.ID {
		t.Fatalf("got %+v", r)
	}
	if !reflect.DeepEqual(r.Rows[0].Steps, []string{"Google", "/", "/docs", "/pricing", "Signed up"}) || r.Rows[0].People != 2 {
		t.Fatalf("row 0 %+v", r.Rows[0])
	}
	if !reflect.DeepEqual(r.Rows[1].Steps, []string{"Direct", "/a", "/b", "…", "/e", "Signed up"}) || r.Rows[1].Share != 1.0/3 {
		t.Fatalf("row 1 %+v", r.Rows[1])
	}
}

func TestPathsPageGoalStopsBeforeGoalPage(t *testing.T) {
	db := fixture(t, landing("A", "a1", "/", "", t0), pv("A", "a1", "/pricing", t0+minute))
	g := mustGoal(t, db, Goal{Name: "Pricing", Kind: "page", Match: "/pricing"})
	r, err := PathsToGoal(db, thirtyDays(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 1 || !reflect.DeepEqual(r.Rows[0].Steps, []string{"Direct", "/", "Pricing"}) {
		t.Fatalf("got %+v", r.Rows)
	}
}

func TestGoalDetailUnknown(t *testing.T) {
	db := fixture(t, pv("A", "a1", "/", t0))
	if _, err := GoalDetail(db, thirtyDays(), 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("detail: %v", err)
	}
	if _, err := PathsToGoal(db, thirtyDays(), 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("paths: %v", err)
	}
}

func TestGoalDetailEmpty(t *testing.T) {
	db := fixture(t)
	g := mustGoal(t, db, Goal{Name: "Pricing", Kind: "page", Match: "/pricing*"})
	d, err := GoalDetail(db, thirtyDays(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Cur.Rate != 0 || d.Sources == nil || d.Landings == nil || len(d.Series) != 31 {
		t.Fatalf("got %+v", d)
	}
	r, err := PathsToGoal(db, thirtyDays(), g.ID)
	if err != nil || r.Rows == nil {
		t.Fatalf("paths %+v %v", r, err)
	}
}

// A conversion sent from a page that stayed open for more than 30 minutes belongs to the visit of
// that page (#463). Someone arrives from Google, opens /signup, fills in the form for 35 minutes
// and submits: the tracker sends nothing while they type, the session has timed out, and the
// Signup event carries a new session id that has no pageview. That is not a visit on any screen,
// yet the path to the goal read "Direct, Signup", the signup counted as a second-visit conversion
// and the purchase as made after one earlier visit.
func TestConversionFromAPageLeftOpenBelongsToItsVisit(t *testing.T) {
	db := fixture(t,
		landing("A", "a1", "/", "www.google.com", t0), pv("A", "a1", "/signup", t0+minute),
		ev("A", "a2", "Signup", ``, t0+36*minute), buy("A", "a2", "20", "USD", t0+37*minute), // a2: events only
		// B converts inside the visit, C on a real second visit: both as before.
		landing("B", "b1", "/pricing", "x.com", t0), ev("B", "b1", "Signup", ``, t0+minute),
		landing("C", "c1", "/", "www.google.com", t0-2*day), landing("C", "c2", "/docs", "", t0), ev("C", "c2", "Signup", ``, t0+minute),
	)
	g := mustGoal(t, db, Goal{Name: "Signed up", Kind: "event", Match: "Signup"})
	p := thirtyDays()
	r, err := PathsToGoal(db, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, row := range r.Rows {
		got[strings.Join(row.Steps, " > ")] = row.People
	}
	want := map[string]int{"Google > / > /signup > Signed up": 1, "X > /pricing > Signed up": 1, "Direct > /docs > Signed up": 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("paths %v, want %v", got, want)
	}
	d, err := GoalDetail(db, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.ByVisit != (VisitSplit{First: 2, Second: 1}) {
		t.Errorf("by visit %+v, want A and B on their first visit and C on the second", d.ByVisit)
	}
	rv, err := Revenue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(rv.Purchases) != 1 || rv.Purchases[0].VisitsBefore != 0 {
		t.Errorf("purchase %+v, want no visit before it", rv.Purchases)
	}
	// The number of visits is what the Sessions list shows: A has one.
	if ss, _, err := Sessions(db, p, "A"); err != nil || len(ss) != 1 {
		t.Errorf("A has %d sessions, want 1 (%v)", len(ss), err)
	}
}

// visitsBefore counts earlier visits; a session with no pageview is not one of them.
func TestVisitsBefore(t *testing.T) {
	ss := []touch{{session: "s1", start: 100}, {session: "s2", start: 200}, {session: "s3", start: 300}}
	for _, c := range []struct {
		session string
		ts      int64
		want    int
	}{
		{"s1", 150, 0}, {"s2", 250, 1}, {"s3", 999, 2},
		{"gone", 250, 1}, // an event-only session after s2 began: it belongs to s2, with s1 before it
		{"gone", 999, 2}, // after s3 began: s3's visit, two before it
		{"gone", 50, 0},  // before any visit
		{"gone", 150, 0}, // belongs to s1
	} {
		if got := visitsBefore(ss, c.session, c.ts); got != c.want {
			t.Errorf("visitsBefore(%s, %d) = %d, want %d", c.session, c.ts, got, c.want)
		}
	}
	if got := visitsBefore(nil, "x", 5); got != 0 {
		t.Errorf("no sessions: %d", got)
	}
}

// The base is the visitors behind the rate, also when nobody converted (#471).
func TestGoalBaseVisitors(t *testing.T) {
	db := fixture(t, pv("A", "a1", "/", t0), pv("B", "b1", "/", t0), pv("C", "c1", "/", t0-30*day))
	g := mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	d, err := GoalDetail(db, thirtyDays(), g.ID)
	if err != nil || d.Cur != (GoalStats{Base: 2}) || *d.Prev != (GoalStats{Base: 1}) {
		t.Fatalf("detail %+v prev %+v, %v", d.Cur, d.Prev, err)
	}
	r, err := GoalReport(db, thirtyDays())
	if err != nil || r[0].Base != 2 || r[0].Prev.Base != 1 || r[0].Rate != 0 {
		t.Fatalf("report %+v, %v", r, err)
	}
}
