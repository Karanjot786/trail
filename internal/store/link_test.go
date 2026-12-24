package store

import "testing"

// An event with LinkAnon and LinkSession moves that private visit's rows to its
// own ids before it is written, in queue order (BUGS.md #35).
func TestLinkMovesThePrivateVisit(t *testing.T) {
	s := openTest(t)
	priv := func(typ, path string, ts int64) Event {
		return Event{SiteID: "s1", Type: typ, AnonID: "p_aaaa", SessionID: "priv1", TS: ts, Path: path, UTMSource: "newsletter"}
	}
	s.Enqueue(priv("pageview", "/", 1000))
	s.Enqueue(priv("pageview", "/pricing", 2000))
	// not this visit: the same private id in an earlier session, and another site with the same ids
	s.Enqueue(Event{SiteID: "s1", Type: "pageview", AnonID: "p_aaaa", SessionID: "priv0", TS: 500, Path: "/"})
	s.Enqueue(Event{SiteID: "s2", Type: "pageview", AnonID: "p_aaaa", SessionID: "priv1", TS: 900, Path: "/"})
	// after consent: time on /pricing, sent under the new ids with the link
	s.Enqueue(Event{SiteID: "s1", Type: "engage", AnonID: "full1", SessionID: "sess1", TS: 9000, Path: "/pricing",
		EngagedMs: 7000, LinkAnon: "p_aaaa", LinkSession: "priv1"})
	// a private event that was still queued, then one more full event carrying the same link
	s.Enqueue(priv("event", "/pricing", 9500))
	s.Enqueue(Event{SiteID: "s1", Type: "pageview", AnonID: "full1", SessionID: "sess1", TS: 9600, Path: "/signup",
		LinkAnon: "p_aaaa", LinkSession: "priv1"})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM events WHERE site_id='s1' AND anon_id='full1' AND session_id='sess1'`); n != 4 {
		t.Errorf("%d rows under the new ids, want 4: two moved pageviews, the queued event, /signup", n)
	}
	if n := count(t, s, `SELECT engaged_ms FROM events WHERE path='/pricing' AND type='pageview'`); n != 7000 {
		t.Errorf("engaged_ms = %d, want 7000: the engage folds into the pageview it was linked to", n)
	}
	if n := count(t, s, `SELECT count(*) FROM events WHERE utm_source='newsletter' AND anon_id='full1'`); n != 3 {
		t.Errorf("%d moved rows kept their source, want 3", n)
	}
	if n := count(t, s, `SELECT count(*) FROM events WHERE anon_id='p_aaaa'`); n != 2 {
		t.Errorf("%d rows left under the private id, want 2: the earlier session and the other site", n)
	}
	if n := count(t, s, `SELECT count(*) FROM events`); n != 6 {
		t.Errorf("%d rows, want 6", n)
	}
}

// An event without both ids of its own cannot take a visit over.
func TestLinkNeedsOwnIDs(t *testing.T) {
	s := openTest(t)
	s.Enqueue(Event{SiteID: "s1", Type: "pageview", AnonID: "p_aaaa", SessionID: "priv1", TS: 1000, Path: "/"})
	s.Enqueue(Event{SiteID: "s1", Type: "event", AnonID: "full1", TS: 2000, Path: "/", LinkAnon: "p_aaaa", LinkSession: "priv1"})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM events WHERE anon_id='p_aaaa' AND session_id='priv1'`); n != 1 {
		t.Errorf("the private visit was moved to an event with no session id")
	}
}

// When a private visit is joined, its pageviews move. A page of that visit that is still open
// sends its time afterwards, under the private ids: FoldSession says where its pageview went.
func TestEngageFollowsItsMovedPageview(t *testing.T) {
	s := openTest(t)
	s.Enqueue(Event{SiteID: "s1", Type: "pageview", AnonID: "p_aaaa", SessionID: "priv1", TS: 1000, Path: "/y"})
	s.Enqueue(Event{SiteID: "s1", Type: "pageview", AnonID: "full1", SessionID: "sess1", TS: 2000, Path: "/x", LinkAnon: "p_aaaa", LinkSession: "priv1"})
	// opened in the private visit after the join: this one stays, and so does its time
	s.Enqueue(Event{SiteID: "s1", Type: "pageview", AnonID: "p_aaaa", SessionID: "priv1", TS: 3000, Path: "/z"})
	for _, path := range []string{"/y", "/z", "/gone"} {
		s.Enqueue(Event{SiteID: "s1", Type: "engage", AnonID: "p_aaaa", SessionID: "priv1", TS: 8000, Path: path, EngagedMs: 6000, FoldSession: "sess1"})
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT engaged_ms FROM events WHERE path='/y' AND anon_id='full1' AND session_id='sess1'`); n != 6000 {
		t.Errorf("moved /y has engaged_ms %d, want the 6000 of its engage", n)
	}
	if n := count(t, s, `SELECT engaged_ms FROM events WHERE path='/z' AND anon_id='p_aaaa' AND session_id='priv1' AND type='pageview'`); n != 6000 {
		t.Errorf("/z, still private, has engaged_ms %d, want 6000", n)
	}
	// no pageview in either session: stored as a row under its own ids, as before
	if n := count(t, s, `SELECT count(*) FROM events WHERE type='engage' AND path='/gone' AND anon_id='p_aaaa' AND session_id='priv1'`); n != 1 {
		t.Errorf("%d engage rows for /gone under the private ids, want 1", n)
	}
	if n := count(t, s, `SELECT count(*) FROM events`); n != 4 {
		t.Errorf("%d rows, want 4: three pageviews and the engage with no pageview", n)
	}
}
