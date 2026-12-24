package query

import (
	"database/sql"
	"fmt"
	"testing"

	"trail/internal/store"
)

// privID is the id the server gives a private visitor: "p_" and 22 hex characters, new every day.
func privID(person, day int) string { return fmt.Sprintf("p_%022x", person*100+day) }

// privateSite is three days of one site. Three people without a cookie come every day, so each is
// a new p_ id each day (9 ids); they arrive from Google on the first day and directly after. One
// buys on the last day. A visitor with a cookie and a signed-in user come on all three days too.
func privateSite(t *testing.T) *sql.DB {
	t.Helper()
	var evs []store.Event
	for d := range 3 {
		ts := t0 - int64(2-d)*day
		for person := range 3 {
			id := privID(person, d)
			ref := ""
			if d == 0 {
				ref = "www.google.com"
			}
			evs = append(evs, landing(id, "s"+id, "/pricing", ref, ts))
		}
		evs = append(evs, landing("cookie-visitor", fmt.Sprintf("c%d", d), "/pricing", "x.com", ts))
		// A private id that identify() tied to a user is that user, not a private visitor.
		evs = append(evs, landing(privID(9, d), fmt.Sprintf("u%d", d), "/pricing", "", ts), identify(privID(9, d), fmt.Sprintf("u%d", d), "ada", ts+1))
	}
	last := privID(0, 2)
	evs = append(evs, buy(last, "s"+last, "50", "USD", t0+minute), buy("cookie-visitor", "c2", "20", "USD", t0+minute),
		ev(last, "s"+last, "Signup", ``, t0+2*minute), ev("cookie-visitor", "c2", "Signup", ``, t0+2*minute))
	return fixture(t, evs...)
}

// The reports say how many of their people were counted without a cookie, because those numbers
// mean something else (#456, #457): such a visitor is one person on one day, so a range adds up
// their days, and a purchase, a goal or a funnel step cannot be linked to an earlier day.
func TestReportsCountPrivatePeople(t *testing.T) {
	db := privateSite(t)
	var direct int
	if err := db.QueryRow(`SELECT count(DISTINCT anon_id) FROM events WHERE site_id='s' AND type='pageview' AND anon_id LIKE 'p\_%' ESCAPE '\'
  AND anon_id NOT IN (SELECT anon_id FROM identity_map WHERE site_id='s')`).Scan(&direct); err != nil {
		t.Fatal(err)
	}
	three := b3Win(t0-3*day, t0+hour, 0, 0)
	st := mustStats(t, db, three)
	if direct != 9 || st.Visitors != 11 || st.PrivateVisitors != direct {
		t.Errorf("3 days: %d visitors, %d of them private, direct SQL %d; want 11, 9 and 9", st.Visitors, st.PrivateVisitors, direct)
	}
	one := b3Win(t0-hour, t0+hour, t0-day-hour, t0-day+hour)
	if st := mustStats(t, db, one); st.Visitors != 5 || st.PrivateVisitors != 3 || st.Prev == nil || st.Prev.PrivateVisitors != 3 {
		t.Errorf("1 day: %d visitors, %d private, prev %+v; want 5, 3 and 3 before", st.Visitors, st.PrivateVisitors, st.Prev)
	}

	// Revenue: the private buyer's purchase is credited to Direct, the source of the same day, though
	// the person first came from Google two days earlier. The report says how many purchases that is.
	rv, err := Revenue(db, three)
	if err != nil {
		t.Fatal(err)
	}
	if rv.Cur.Purchases != 2 || rv.PrivatePurchases != 1 {
		t.Errorf("revenue: %d purchases, %d by private visitors; want 2 and 1", rv.Cur.Purchases, rv.PrivatePurchases)
	}
	rb, err := RevenueBreakdown(db, three, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(rb) != 2 || rb[0].Key != "Direct" || rb[0].RevenueMinor != 5000 || rb[1].Key != "X" {
		t.Errorf("revenue by source %+v, want Direct 5000 (the private buyer) then X", rb)
	}

	g := mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	gd, err := GoalDetail(db, three, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gd.Cur.Visitors != 2 || gd.PrivateConverters != 1 {
		t.Errorf("goal detail: %d converters, %d private; want 2 and 1", gd.Cur.Visitors, gd.PrivateConverters)
	}

	// A funnel over several days: all three private people saw /pricing on day one, but the one who
	// signed up on day three is a different id by then, so the funnel cannot join the two.
	f, err := CreateFunnel(db, "s", Funnel{Name: "Buy", WindowMs: 7 * day, Steps: []FunnelStep{{Kind: "page", Match: "/pricing"}, {Kind: "event", Match: "Signup"}}})
	if err != nil {
		t.Fatal(err)
	}
	fr, err := FunnelReport(db, three, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fr.Started != 11 || fr.PrivateStarted != 9 || fr.Steps[1].Reached != 2 {
		t.Errorf("funnel: %d started, %d private, %d reached Signup; want 11, 9 and 2", fr.Started, fr.PrivateStarted, fr.Steps[1].Reached)
	}
}

// Only the server's own private ids count as private: a visitor with a cookie whose id happens to
// begin with p_, and a private id that was identified, do not.
func TestPrivateIDShape(t *testing.T) {
	for id, want := range map[string]bool{privID(1, 1): true, "p_short": false, "p_" + "0123456789abcdef0123456789": false, "19b0aaaaaaaa1111": false} {
		if got := privateID(id, false); got != want {
			t.Errorf("privateID(%q) = %v, want %v", id, got, want)
		}
	}
	if privateID(privID(1, 1), true) {
		t.Error("an identified person is not a private visitor")
	}
	db := fixture(t, pv("p_short", "s1", "/", t0), pv(privID(1, 1), "s2", "/", t0))
	if st := mustStats(t, db, around()); st.Visitors != 2 || st.PrivateVisitors != 1 {
		t.Errorf("%d visitors, %d private; want 2 and 1", st.Visitors, st.PrivateVisitors)
	}
}
