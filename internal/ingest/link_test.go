package ingest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"trail/internal/enrich"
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

// ids returns "anon/session" of the one row with this event name.
func ids(t *testing.T, st *store.Store, name string) string {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := st.DB().QueryRow(`SELECT anon_id||'/'||session_id FROM events WHERE name=?`, name).Scan(&id); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return id
}

// track('Signup'); identify(id); router.push('/dashboard'): the pageview is
// posted at once and joins the visit, Signup follows in the leave batch. Both
// times are arrival minus age, so a leave batch that takes longer on the way
// makes Signup look younger than the join it came before.
func TestSignupBeforeTheJoinOnASlowerRequest(t *testing.T) {
	const signup = `{"s":"s1","t":"event","m":"p","n":"Signup","u":"https://example.com/","c":2010,"k":"%s"}`
	const engage = `{"s":"s1","t":"engage","m":"p","e":4000,"u":"https://example.com/","c":2010,"k":"%s"}`
	const identify = `{` + fullHead + `,"t":"identify","uid":"u1","u":"https://example.com/","c":2005,"k":"%s"}`
	for name, c := range map[string]struct {
		slower time.Duration // how much longer the leave batch takes than the pageview did
		batch  []string
	}{
		"50 ms slower, identify in the batch": {50 * time.Millisecond, []string{signup, engage, identify}},
		"20 s slower, identify in the batch":  {20 * time.Second, []string{signup, engage, identify}},
		"50 ms slower, private events only":   {50 * time.Millisecond, []string{signup, engage}},
	} {
		t.Run(name, func(t *testing.T) {
			clk, st, h := lateHandler(t, 9, 0)
			k := post(h, landing).Header().Get("X-Trail-K")
			clk.add(time.Minute) // Signup is made 10 ms before the pageview of /dashboard
			post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/dashboard","k":"`+k+`"}`)
			clk.add(2*time.Second + c.slower)
			post(h, strings.ReplaceAll("["+strings.Join(c.batch, ",")+"]", "%s", k))
			if got := ids(t, st, "Signup"); got != "anon-new/sess-new" {
				t.Errorf("Signup is under %s, want anon-new/sess-new", got)
			}
			// landing with its time, /dashboard, Signup, and identify if sent
			if v, s, n := visits(t, st); v != 1 || s != 1 || n != 1+len(c.batch) {
				t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, %d", v, s, n, 1+len(c.batch))
			}
			if ms := pageEngaged(t, st, `path='/'`); ms != 4000 {
				t.Errorf("landing engaged_ms=%d, want 4000", ms)
			}
		})
	}
}

// Calls queued before the tracker loads, first visit, default mode: track() is
// private, identify() upgrades, and the pageview is a full one. No private
// pageview was ever sent, so there is no token; the batch itself says that both
// events come from one page.
func TestTrackThenIdentifyBeforeTheFirstPageview(t *testing.T) {
	_, st, h := lateHandler(t, 9, 0)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/?utm_source=newsletter"}`)
	post(h, `[{"s":"s1","t":"event","m":"p","n":"App open","u":"https://example.com/"},`+
		`{`+fullHead+`,"t":"identify","uid":"u1","u":"https://example.com/"}]`)
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3", v, s, n)
	}
}

// track() and identify() after 40 minutes on the landing page, then the page is
// left: the private event is past the 30 idle minutes, and must not become a
// second visitor beside the visit that this same batch joins.
func TestSignupAfterALongReadJoinsWithItsBatch(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	k := post(h, landing).Header().Get("X-Trail-K")
	c.add(40 * time.Minute)
	post(h, `[{"s":"s1","t":"event","m":"p","n":"Signup","u":"https://example.com/","k":"`+k+`"},`+
		`{`+fullHead+`,"t":"identify","uid":"u1","u":"https://example.com/","k":"`+k+`"},`+
		`{`+fullHead+`,"t":"engage","e":2400000,"u":"https://example.com/","k":"`+k+`"}]`)
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3", v, s, n)
	}
}

// The allowance for a slow request must not reach other people behind the same
// address: a page they open a moment after the yes, and an event of someone who
// said yes themselves, are not the first person's.
func TestSlowRequestAllowanceSparesOthers(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	k := post(h, landing).Header().Get("X-Trail-K")
	c.add(time.Minute)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/signup","k":"`+k+`"}`)
	c.add(time.Second)
	post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/pricing","k":"`+k+`"}`)
	post(h, `[{"s":"s1","t":"event","m":"p","n":"Theirs","u":"https://example.com/pricing","k":"`+k+`"},`+
		`{"s":"s1","t":"engage","m":"p","e":7000,"u":"https://example.com/pricing","k":"`+k+`"},`+
		`{"s":"s1","m":"f","a":"anon-other","ss":"sess-other","t":"identify","uid":"u2","u":"https://example.com/pricing","k":"`+k+`"}]`)
	if got := ids(t, st, "Theirs"); got != "anon-other/sess-other" {
		t.Errorf("the other person's event is under %s, want anon-other/sess-other", got)
	}
	// their time on /pricing stays with their pageview, not in the first person's session
	if ms := pageEngaged(t, st, `path='/pricing'`); ms != 7000 {
		t.Errorf("/pricing engaged_ms=%d, want 7000", ms)
	}
	var anon string
	if err := st.DB().QueryRow(`SELECT anon_id FROM events WHERE path='/pricing' AND type='pageview'`).Scan(&anon); err != nil {
		t.Fatal(err)
	}
	if anon == "anon-new" {
		t.Error("a page opened after the yes moved to the first person")
	}
}

// Which visits were joined is kept in memory. A page that was open before a
// restart still sends its token afterwards, and must not join the visit a
// second time: by then it holds pages that others behind the address opened
// after the yes.
func TestRestartDoesNotJoinAgain(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	st, reg := newRegistry(t, map[string]string{"s1": "example.com"})
	geo, err := enrich.OpenGeo("")
	if err != nil {
		t.Fatal(err)
	}
	start := func() http.Handler {
		return New(st, geo, reg, WithPrivate(NewPrivate(time.UTC, c.now)), withNow(c.now))
	}
	h := start()
	k := post(h, landing).Header().Get("X-Trail-K")
	c.add(time.Minute)
	post(h, `{`+fullHead+`,"t":"pageview","u":"https://example.com/signup","k":"`+k+`"}`) // one of them accepts
	c.add(time.Minute)
	post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/pricing"}`) // someone else, same address and browser
	c.add(time.Minute)
	h = start() // the restart
	// the first one goes on
	post(h, `{`+fullHead+`,"t":"event","n":"Signup","u":"https://example.com/signup","k":"`+k+`"}`)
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

	// A visit that begins after the restart is joined as always, also when its
	// first page still came with a token from before.
	k2 := post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/docs","k":"`+k+`"}`).Header().Get("X-Trail-K")
	post(h, `{"s":"s1","m":"f","a":"anon-two","ss":"sess-two","t":"pageview","u":"https://example.com/docs/install","k":"`+k2+`"}`)
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var anon string
	if err := st.DB().QueryRow(`SELECT anon_id FROM events WHERE path='/docs'`).Scan(&anon); err != nil {
		t.Fatal(err)
	}
	if anon != "anon-two" {
		t.Errorf("/docs is under %s, want anon-two: a visit of after the restart was not joined", anon)
	}
}

// Two people behind one address and browser, each with a page open. One says yes and the
// shared visit moves to that person, the other's pageview with it. The other's page is still
// open: when it is left, its time must follow its pageview, not stay behind as a visit that
// holds nothing else.
func TestTimeOnAPageFollowsItWhenItsVisitIsJoined(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	x, y := &tab{h: h}, &tab{h: h}
	x.post(t, `"t":"pageview","m":"p","u":"https://example.com/x"`)
	y.post(t, `"t":"pageview","m":"p","u":"https://example.com/y"`)
	c.add(10 * time.Second)
	x.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"pageview","u":"https://example.com/x2"`) // X accepts and moves on
	c.add(6 * time.Second)
	y.post(t, `"t":"engage","m":"p","u":"https://example.com/y","e":6279`) // Y leaves
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3: the engage folded, no visit left behind", v, s, n)
	}
	if ms := pageEngaged(t, st, `path='/y' AND anon_id='anon-new'`); ms != 6279 {
		t.Errorf("/y engaged_ms=%d, want 6279", ms)
	}

	// A page the other one opens after the yes stays private, and keeps its time.
	c.add(time.Second)
	y.post(t, `"t":"pageview","m":"p","u":"https://example.com/y2"`)
	c.add(5 * time.Second)
	y.post(t, `"t":"engage","m":"p","u":"https://example.com/y2","e":5000`)
	if v, s, n := visits(t, st); v != 2 || s != 2 || n != 4 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 2, 2, 4 after the other one's next page", v, s, n)
	}
	if ms := pageEngaged(t, st, `path='/y2' AND anon_id LIKE 'p\_%' ESCAPE '\'`); ms != 5000 {
		t.Errorf("/y2 engaged_ms=%d, want 5000 on the private pageview", ms)
	}
}

// The time of a page that the other one opened after the yes never goes to the first person,
// also when its own pageview is missing (lost on the way) and the first person has a pageview
// of the same path.
func TestTimeOnAPageOpenedAfterTheJoinStaysOut(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	x, y := &tab{h: h}, &tab{h: h}
	x.post(t, `"t":"pageview","m":"p","u":"https://example.com/x"`)
	y.post(t, `"t":"pageview","m":"p","u":"https://example.com/y"`)
	c.add(10 * time.Second)
	x.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"pageview","u":"https://example.com/pricing"`) // X accepts
	c.add(time.Minute)
	y.post(t, `"t":"pageview","m":"p","u":"https://example.com/y2"`) // Y's token is from after the yes now
	c.add(9 * time.Second)
	y.post(t, `"t":"engage","m":"p","u":"https://example.com/pricing","e":9000`) // Y's /pricing pageview never arrived
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if ms := pageEngaged(t, st, `path='/pricing' AND anon_id='anon-new'`); ms != 0 {
		t.Errorf("the first person's /pricing has engaged_ms=%d, want 0: that time is somebody else's", ms)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM events WHERE type='engage' AND path='/pricing' AND anon_id LIKE 'p\_%' ESCAPE '\'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d engage rows for /pricing under the private id, want 1", n)
	}
}

// Two tabs of one browser in the default mode. The visitor says yes in the second, and the
// first follows on its next send: its time on page is then a full-mode engage that still
// carries the token of its private pageview. That pageview went with the visit to the session
// the yes began, and the time must find it there, whatever session id the engage has: the
// joined one, none (a tracker that read the session before it followed), or one of its own
// (the first tab landed from a campaign, and the tracker began a session for that source).
func TestTimeOnAPageOpenDuringTheYesInAnotherTab(t *testing.T) {
	for name, c := range map[string]struct{ landing, ss string }{
		"the joined session": {"https://example.com/", `"ss":"sess-new",`},
		"no session id":      {"https://example.com/", ``},
		"its own session":    {"https://example.com/?utm_source=newsletter", `"ss":"sess-two",`},
	} {
		t.Run(name, func(t *testing.T) {
			clk, st, h := lateHandler(t, 9, 0)
			one, two := &tab{h: h}, &tab{h: h}
			one.post(t, `"t":"pageview","m":"p","u":"`+c.landing+`"`)
			two.post(t, `"t":"pageview","m":"p","u":"https://example.com/pricing"`)
			clk.add(10 * time.Second)
			two.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"event","n":"Signup","u":"https://example.com/pricing"`) // the yes, then track()
			clk.add(5 * time.Minute)
			one.post(t, `"m":"f","a":"anon-new",`+c.ss+`"t":"engage","e":300000,"u":"`+c.landing+`"`) // the first tab is hidden
			if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
				t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3: two pageviews and Signup, the engage folded", v, s, n)
			}
			if ms := pageEngaged(t, st, `path='/' AND session_id='sess-new'`); ms != 300000 {
				t.Errorf("landing engaged_ms=%d, want 300000", ms)
			}
		})
	}
}

// The visitor accepts the banner at once and reads the page for 40 minutes. The session the
// tracker began at the yes is over by then, so the next event begins another, and that one
// joins the visit: the landing pageview moves there. The page's time still names the session
// of the yes, where nothing was ever stored (BUGS.md #121, #355).
func TestLongReadAfterTheYesKeepsItsTime(t *testing.T) {
	const late = `"m":"f","a":"anon-new","ss":"sess-late"`
	const engage = `"m":"f","a":"anon-new","ss":"sess-new","t":"engage","e":2400000,"u":"https://example.com/"`
	for name, send := range map[string]func(t *testing.T, c *clock, b *tab){
		"then an outbound click": func(t *testing.T, c *clock, b *tab) {
			w := post(b.h, `[{"s":"s1","k":"`+b.k+`",`+late+`,"t":"outbound","d":{"url":"https://other.example/"},"u":"https://example.com/","c":1000},`+
				`{"s":"s1","k":"`+b.k+`",`+engage+`}]`)
			if w.Code != http.StatusNoContent {
				t.Fatalf("status %d", w.Code)
			}
		},
		"then a navigation in a single-page app": func(t *testing.T, c *clock, b *tab) {
			b.post(t, late+`,"t":"pageview","u":"https://example.com/pricing"`) // sent at once
			c.add(time.Minute)
			b.post(t, engage+`,"c":60000`) // waits for the leave batch
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, st, h := lateHandler(t, 9, 0)
			b := &tab{h: h}
			b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
			c.add(40 * time.Minute) // consent(true) right after the load sends nothing
			send(t, c, b)
			if v, s, n := visits(t, st); v != 1 || s != 1 || n != 2 {
				t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 2: no engage row left in a session of its own", v, s, n)
			}
			var ms, dwell int
			if err := st.DB().QueryRow(`SELECT engaged_ms, dwell_ms FROM events WHERE type='pageview' AND path='/' AND session_id='sess-late'`).Scan(&ms, &dwell); err != nil {
				t.Fatal(err)
			}
			if ms != 2400000 || dwell != 2400000 {
				t.Errorf("landing engaged_ms=%d dwell_ms=%d, want 2400000 and 2400000", ms, dwell)
			}
		})
	}
}

// Someone else behind the same address said yes first and the shared visit went to that
// person. A second person who says yes later is not joined to it (a visit is joined once), and
// their time is not folded into the first person's session either.
func TestTimeOfASecondPersonStaysOutOfTheJoinedSession(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	x, y := &tab{h: h}, &tab{h: h}
	x.post(t, `"t":"pageview","m":"p","u":"https://example.com/"`)
	c.add(10 * time.Second)
	x.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"pageview","u":"https://example.com/pricing"`) // X accepts
	c.add(time.Minute)
	y.post(t, `"t":"pageview","m":"p","u":"https://example.com/pricing"`) // Y opens the page X is on
	c.add(time.Minute)
	y.post(t, `"m":"f","a":"anon-other","ss":"sess-other","t":"engage","e":60000,"u":"https://example.com/pricing"`) // Y accepts and leaves
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if ms := pageEngaged(t, st, `path='/pricing' AND anon_id='anon-new'`); ms != 0 {
		t.Errorf("the first person's /pricing has engaged_ms=%d, want 0: that time is somebody else's", ms)
	}
}
