package ingest

import (
	"net/http"
	"testing"
	"time"

	"trail/internal/store"
)

// A default-mode visit starts private. When the visitor accepts the banner, or
// is identified, the tracker goes on in full mode under a new stored id and
// still sends the visit token it was given (BUGS.md #35, #123).

const (
	landing  = `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter&utm_campaign=june","r":"https://news.example.org/issue/7"}`
	fullHead = `"s":"s1","m":"f","a":"anon-new","ss":"sess-new"`
)

func TestConsentJoinsThePrivateVisit(t *testing.T) {
	st, h := setup(t)
	k := post(h, landing).Header().Get("X-Trail-K")
	if k == "" {
		t.Fatal("no visit token")
	}
	// consent on the landing page: its time on page and the next pageview are full-mode events
	post(h, `[{`+fullHead+`,"t":"engage","e":5000,"u":"https://example.com/?utm_source=newsletter&utm_campaign=june","k":"`+k+`"}]`)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/signup","r":"https://example.com/","k":"`+k+`"}`)
	post(h, `{`+fullHead+`,"t":"event","n":"Signup","u":"https://example.com/signup","k":"`+k+`"}`)

	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want one visitor, one session, 3 rows (engage folded)", v, s, n)
	}
	var anon, sess, src, ref string
	var eng int
	if err := st.DB().QueryRow(`SELECT anon_id, session_id, utm_source, referrer_host, engaged_ms FROM events WHERE path='/'`).
		Scan(&anon, &sess, &src, &ref, &eng); err != nil {
		t.Fatal(err)
	}
	if anon != "anon-new" || sess != "sess-new" {
		t.Errorf("landing pageview is (%s, %s), want it moved to (anon-new, sess-new)", anon, sess)
	}
	if src != "newsletter" || ref != "news.example.org" {
		t.Errorf("landing source = utm %q, referrer %q: lost in the move", src, ref)
	}
	if eng != 5000 {
		t.Errorf("landing engaged_ms = %d, want the 5000 of the engage sent after consent", eng)
	}
}

// A track() call made before the banner was answered waits in the tracker's
// queue as a private event and leaves in the same batch as the full ones.
func TestConsentJoinsEventsQueuedBeforeIt(t *testing.T) {
	st, h := setup(t)
	k := post(h, landing).Header().Get("X-Trail-K")
	post(h, `[{"s":"s1","t":"event","m":"p","n":"Banner shown","u":"https://example.com/","k":"`+k+`"},`+
		`{`+fullHead+`,"t":"event","n":"Signup","u":"https://example.com/","k":"`+k+`"}]`)
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3", v, s, n)
	}
}

func TestLinkLeavesOtherVisitsAlone(t *testing.T) {
	st, h := setup(t)
	k := post(h, landing).Header().Get("X-Trail-K")
	// someone else, another address: their private visit must stay theirs
	postFrom(h, privPV, hdrIP("198.51.100.9"))
	// a full-mode visitor who never was private sends no token
	post(h, pageview)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/signup","k":"`+k+`"}`)
	if v, s, _ := visits(t, st); v != 3 || s != 3 {
		t.Errorf("visitors=%d sessions=%d, want 3 and 3: the linked one, the other private one, the full one", v, s)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM events WHERE anon_id='anon-new'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d rows under the new id, want its landing page and /signup", n)
	}
}

func TestLinkIgnoresBadTokens(t *testing.T) {
	st, h := newHandler(t, map[string]string{"s1": "example.com", "s2": "example.org"})
	k := post(h, landing).Header().Get("X-Trail-K")
	forged := []byte(k)
	forged[20] ^= 1
	for name, tok := range map[string]string{"forged": string(forged), "garbage": "not a token", "empty": ""} {
		if w := post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/x","k":"`+tok+`"}`); w.Code != 204 {
			t.Errorf("%s token: status %d, want the event kept", name, w.Code)
		}
	}
	// a token of site s1 presented on site s2
	postFrom(h, `{"s":"s2","m":"f","a":"anon-new","ss":"sess-new","t":"pageview","u":"https://example.org/","k":"`+k+`"}`,
		map[string]string{"Origin": "https://example.org"})
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var anon string
	if err := st.DB().QueryRow(`SELECT anon_id FROM events WHERE site_id='s1' AND path='/'`).Scan(&anon); err != nil {
		t.Fatal(err)
	}
	if anon == "anon-new" {
		t.Error("a bad token moved the private visit")
	}
}

// Several people behind one address and browser share a private visit. When one
// of them says yes, the pages the visit holds at that moment go along; what the
// others do afterwards stays private, however many events the first one sends.
func TestVisitIsJoinedOnce(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(NewPrivate(time.UTC, c.now)), withNow(c.now))
	k := post(h, landing).Header().Get("X-Trail-K")
	c.add(time.Minute)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/signup","k":"`+k+`"}`) // one of them accepts
	c.add(time.Minute)
	post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/pricing"}`) // someone else, same address and browser
	c.add(time.Minute)
	post(h, `{`+fullHead+`,"t":"event","n":"Signup","u":"https://example.com/signup","k":"`+k+`"}`) // the first one goes on
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var mine, theirs int
	if err := st.DB().QueryRow(`SELECT count(*) FILTER (WHERE anon_id='anon-new'), count(*) FILTER (WHERE anon_id LIKE 'p\_%' ESCAPE '\') FROM events`).Scan(&mine, &theirs); err != nil {
		t.Fatal(err)
	}
	if mine != 3 || theirs != 1 {
		t.Errorf("%d rows under the new id and %d private, want 3 (landing, /signup, Signup) and 1 (/pricing)", mine, theirs)
	}
}

// track() before the banner was answered waits in the tracker's queue as a
// private event. A pageview after the yes can reach the server first.
func TestEventMadeBeforeTheJoinGoesAlong(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(NewPrivate(time.UTC, c.now)), withNow(c.now))
	k := post(h, landing).Header().Get("X-Trail-K")
	c.add(time.Minute)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/app","k":"`+k+`"}`)
	c.add(30 * time.Second)
	// the leave batch: an event made 60 s ago (before the yes), and the same visitor's later private event must not exist,
	// so the second one stands for somebody else behind the address: made now, it stays private
	post(h, `[{"s":"s1","t":"event","m":"p","n":"Banner shown","u":"https://example.com/","c":60000,"k":"`+k+`"},`+
		`{"s":"s1","t":"event","m":"p","n":"Later","u":"https://example.com/","k":"`+k+`"}]`)
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var banner, later string
	if err := st.DB().QueryRow(`SELECT anon_id||'/'||session_id FROM events WHERE name='Banner shown'`).Scan(&banner); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRow(`SELECT anon_id FROM events WHERE name='Later'`).Scan(&later); err != nil {
		t.Fatal(err)
	}
	if banner != "anon-new/sess-new" {
		t.Errorf("the event made before the yes is under %s, want anon-new/sess-new", banner)
	}
	if later == "anon-new" {
		t.Error("a private event made after the join was moved too")
	}
}

// The server answers 503 when its queue is full, and the tracker sends the
// batch again: the visit must still be joined then.
func TestRefusedJoinIsDoneOnTheRetry(t *testing.T) {
	st, h := setup(t)
	k := post(h, landing).Header().Get("X-Trail-K")
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	for range 10000 {
		st.Enqueue(store.Event{SiteID: "s1", Type: "pageview", AnonID: "filler", SessionID: "filler", Path: "/f"})
	}
	full := `{` + fullHead + `,"t":"pageview","u":"https://example.com/signup","k":"` + k + `"}`
	if w := post(h, full); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 from the full queue", w.Code)
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if w := post(h, full); w.Code != http.StatusNoContent {
		t.Fatalf("retry: status %d", w.Code)
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var anon string
	if err := st.DB().QueryRow(`SELECT anon_id FROM events WHERE path='/' AND utm_source='newsletter'`).Scan(&anon); err != nil {
		t.Fatal(err)
	}
	if anon != "anon-new" {
		t.Errorf("landing pageview is under %s after the retry, want anon-new", anon)
	}
}

// Consent, or identify(), after a long read with a tab switch in between: the
// late engage in the middle must not make the page forget its landing visit.
func TestConsentAfterALongReadJoinsTheLandingVisit(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
	c.add(45 * time.Minute)
	b.post(t, `"t":"engage","m":"p","u":"https://example.com/","e":2700000`)
	c.add(time.Minute)
	b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"pageview","u":"https://example.com/signup"`)
	b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"event","n":"Signup","u":"https://example.com/signup"`)
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3", v, s, n)
	}
	if ms := pageEngaged(t, st, `anon_id='anon-new' AND utm_source='newsletter'`); ms != 2700000 {
		t.Errorf("landing engaged_ms=%d, want 2700000", ms)
	}
}
