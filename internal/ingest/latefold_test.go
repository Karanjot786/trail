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
