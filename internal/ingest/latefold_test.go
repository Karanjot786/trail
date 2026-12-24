package ingest

import (
	"net/http"
	"testing"
	"time"

	"trail/internal/store"
)

// The tracker sends time on page when the page is left. For a long read that is
// more than 30 minutes after the pageview, sometimes after midnight (BUGS.md
// #355, #121): the engage must still fold into its pageview and must not start
// a visit of its own.

// visits flushes and counts distinct visitors, sessions and rows.
func visits(t *testing.T, st *store.Store) (visitors, sessions, n int) {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRow(`SELECT count(DISTINCT anon_id), count(DISTINCT session_id), count(*) FROM events`).Scan(&visitors, &sessions, &n); err != nil {
		t.Fatal(err)
	}
	return visitors, sessions, n
}

func lateHandler(t *testing.T, hh, mm int) (*clock, *store.Store, http.Handler) {
	t.Helper()
	c := newClock(time.UTC, hh, mm)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(NewPrivate(time.UTC, c.now)), withNow(c.now))
	return c, st, h
}

func lateEngage(k string) string {
	return `{"s":"s1","t":"engage","m":"p","e":540000,"sc":80,"u":"https://example.com/a","k":"` + k + `"}`
}

func TestEngageAfter30MinFoldsIntoItsPageview(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	k := post(h, privPV).Header().Get("X-Trail-K")
	c.add(45 * time.Minute)
	if w := post(h, lateEngage(k)); w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 1 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want the engage folded into the one pageview", v, s, n)
	}
	var eng, scroll int
	if err := st.DB().QueryRow(`SELECT engaged_ms, scroll_pct FROM events WHERE type='pageview'`).Scan(&eng, &scroll); err != nil {
		t.Fatal(err)
	}
	if eng != 540000 || scroll != 80 {
		t.Errorf("pageview engaged_ms=%d scroll=%d, want 540000 and 80", eng, scroll)
	}
}

func TestEngageAfterMidnightFoldsIntoItsPageview(t *testing.T) {
	c, st, h := lateHandler(t, 23, 20)
	k := post(h, privPV).Header().Get("X-Trail-K")
	c.add(58 * time.Minute) // 00:18 the next day
	post(h, lateEngage(k))
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 1 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want no new person and no new visit", v, s, n)
	}
	var eng int
	if err := st.DB().QueryRow(`SELECT engaged_ms FROM events WHERE type='pageview'`).Scan(&eng); err != nil {
		t.Fatal(err)
	}
	if eng != 540000 {
		t.Errorf("pageview engaged_ms=%d, want 540000", eng)
	}
}

// The 30-minute rule itself stays: the next pageview after the long read is a
// new visit, and a late engage does not keep the old one open.
func TestLateEngageDoesNotExtendTheVisit(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	k := post(h, privPV).Header().Get("X-Trail-K")
	c.add(45 * time.Minute)
	post(h, lateEngage(k))
	c.add(time.Minute)
	post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/b"}`)
	if v, s, n := visits(t, st); v != 1 || s != 2 || n != 2 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want one visitor, two visits, two pageviews", v, s, n)
	}
}

// Another tab of the same visitor started a newer session: the engage of the
// old tab still belongs to the old tab's pageview.
func TestEngageFoldsByItsOwnTokenNotTheNewestSession(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	k := post(h, privPV).Header().Get("X-Trail-K")
	c.add(35 * time.Minute)
	post(h, privPV) // second tab, same path: a new session after 35 idle minutes
	c.add(time.Minute)
	post(h, lateEngage(k))
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	rs, err := st.DB().Query(`SELECT engaged_ms FROM events WHERE type='pageview' ORDER BY ts`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var got []int
	for rs.Next() {
		var e int
		if err := rs.Scan(&e); err != nil {
			t.Fatal(err)
		}
		got = append(got, e)
	}
	if len(got) != 2 || got[0] != 540000 || got[1] != 0 {
		t.Errorf("engaged_ms by pageview = %v, want [540000 0]", got)
	}
}

// tab sends events the way t.js does: every event carries the last visit token
// an answer brought, and every answer is read.
type tab struct {
	h http.Handler
	k string
}

func (b *tab) post(t *testing.T, body string) {
	t.Helper()
	w := post(b.h, `{"s":"s1","k":"`+b.k+`",`+body+`}`)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d for %s", w.Code, body)
	}
	if k := w.Header().Get("X-Trail-K"); k != "" {
		b.k = k
	}
}

const (
	tabPV     = `"t":"pageview","m":"p","u":"https://example.com/a"`
	tabEngage = `"t":"engage","m":"p","u":"https://example.com/a","e":`
)

func pageEngaged(t *testing.T, st *store.Store, where string) int {
	t.Helper()
	var ms int
	if err := st.DB().QueryRow(`SELECT engaged_ms FROM events WHERE type='pageview' AND ` + where).Scan(&ms); err != nil {
		t.Fatal(err)
	}
	return ms
}

// A visitor who switches tabs sends several engages for one page. The answer to
// a late one must not hand the page the token of another session, or the next
// one is stored there, with no pageview to fold into.
func TestEveryLateEngageOfAPageFolds(t *testing.T) {
	for name, start := range map[string][2]int{"after 30 minutes": {9, 0}, "after midnight": {23, 20}} {
		t.Run(name, func(t *testing.T) {
			c, st, h := lateHandler(t, start[0], start[1])
			b := &tab{h: h}
			b.post(t, tabPV)
			c.add(45 * time.Minute)
			b.post(t, tabEngage+`540000`)
			c.add(5 * time.Minute)
			b.post(t, tabEngage+`840000`)
			c.add(50 * time.Minute)
			b.post(t, tabEngage+`900000`)
			if v, s, n := visits(t, st); v != 1 || s != 1 || n != 1 {
				t.Errorf("visitors=%d sessions=%d rows=%d, want every engage folded into the one pageview", v, s, n)
			}
			if ms := pageEngaged(t, st, `1`); ms != 900000 {
				t.Errorf("engaged_ms=%d, want the 900000 of the last engage", ms)
			}
		})
	}
}

// Two tabs opened from two campaigns are two sessions of one visitor: each tab's
// time stays with its own page, without any 30-minute wait.
func TestTwoTabsFromTwoSourcesKeepTheirTime(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	one, two := &tab{h: h}, &tab{h: h}
	one.post(t, `"t":"pageview","m":"p","u":"https://example.com/a?utm_source=google"`)
	c.add(time.Minute)
	two.post(t, `"t":"pageview","m":"p","u":"https://example.com/a?utm_source=facebook"`)
	for _, ms := range []string{"60000", "90000"} {
		c.add(time.Minute)
		one.post(t, tabEngage+ms)
	}
	two.post(t, tabEngage+`5000`)
	if v, s, n := visits(t, st); v != 1 || s != 2 || n != 2 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 2, 2", v, s, n)
	}
	if g, f := pageEngaged(t, st, `utm_source='google'`), pageEngaged(t, st, `utm_source='facebook'`); g != 90000 || f != 5000 {
		t.Errorf("engaged_ms google=%d facebook=%d, want 90000 and 5000", g, f)
	}
}

// Failed events are sent again in one batch, which can hold several pageviews.
// The browser is on the last one, so that is the one its token must name.
func TestBatchAnswersWithTheLastPageviewsToken(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	k := post(h, `[{"s":"s1",`+tabPV+`},{"s":"s1","t":"pageview","m":"p","u":"https://example.com/b?utm_source=google"},`+
		`{"s":"s1",`+tabEngage+`1000}]`).Header().Get("X-Trail-K")
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var want string
	if err := st.DB().QueryRow(`SELECT session_id FROM events WHERE path='/b'`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	key, err := st.EngageKey()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := openVisit(key, "s1", k, c.now()); !ok || v.Session != want {
		t.Errorf("token names session %q, want %q of the last pageview", v.Session, want)
	}
}

// track() early on a page that is then read for a long time waits for the leave
// batch. It belongs to the visit it was made in, as in full mode, or it is a
// visit of its own with no pageview and no source.
func TestEventMadeEarlyAndSentLateStaysInItsVisit(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	b.post(t, tabPV)
	c.add(45 * time.Minute)
	b.post(t, `"t":"event","m":"p","n":"Signup","u":"https://example.com/a","c":2640000`) // made at 09:01
	b.post(t, tabEngage+`540000`)
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 2 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 2 (pageview and Signup)", v, s, n)
	}
	// made after more than 30 idle minutes: a new session, as before
	b.post(t, `"t":"event","m":"p","n":"Later","u":"https://example.com/a","c":60000`)
	if v, s, n := visits(t, st); v != 1 || s != 2 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 2, 3 after the late event", v, s, n)
	}
}

// A call queued before the tracker loads is made a moment before the pageview,
// and is sent with that page's token (the tracker reads the token when it
// sends). After a long read it must still land in the visit of its page.
func TestEventMadeBeforeItsPageviewStaysInItsVisit(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	b.post(t, tabPV)
	c.add(45 * time.Minute)
	b.post(t, `"t":"event","m":"p","n":"App open","u":"https://example.com/a","c":2700050`) // 50 ms before the pageview
	b.post(t, tabEngage+`2700000`)
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 2 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 2 (pageview and App open)", v, s, n)
	}
}
