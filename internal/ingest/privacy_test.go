package ingest

import (
	"net/http"
	"testing"
	"time"

	"trail/internal/store"
)

// stored returns the values of one column of every event, in order of arrival.
func stored(t *testing.T, st *store.Store, col string) []string {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	rs, err := st.DB().Query(`SELECT ` + col + ` FROM events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var v string
		if err := rs.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func privView(path, k string) string {
	return `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/` + path + `","k":"` + k + `"}`
}

// A single-page visit that runs past midnight keeps yesterday's id until it ends, not for the
// whole next day (#48), and so no session outlives 24 hours either (#49).
func TestPrivateIDEndsWithTheVisitThatCrossedMidnight(t *testing.T) {
	c := newClock(time.UTC, 23, 50)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(NewPrivate(time.UTC, c.now)))
	from := hdrIP("203.0.113.1")
	k := postFrom(h, privView("1", ""), from).Header().Get("X-Trail-K")
	c.add(15 * time.Minute)
	k = postFrom(h, privView("2", k), from).Header().Get("X-Trail-K") // 00:05, the same visit
	c.add(15 * time.Hour)
	postFrom(h, privView("3", ""), from) // a new tab
	c.add(time.Minute)
	postFrom(h, privView("4", k), from) // the old one again
	ids := stored(t, st, "anon_id")
	if ids[0] != ids[1] {
		t.Errorf("the visit was split at midnight: %v", ids)
	}
	if ids[3] == ids[0] || ids[3] != ids[2] {
		t.Errorf("yesterday's id came back in the afternoon: %v", ids)
	}
}

func TestPrivateKioskSessionEndsAfter24Hours(t *testing.T) {
	c := newClock(time.UTC, 10, 0)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(NewPrivate(time.UTC, c.now)))
	k := ""
	for range 4 * 30 { // 30 hours, a page every 15 minutes
		k = postFrom(h, privView("board", k), hdrIP("203.0.113.1")).Header().Get("X-Trail-K")
		c.add(15 * time.Minute)
	}
	n := map[string]int{}
	for _, s := range stored(t, st, "session_id") {
		n[s]++
	}
	for s, views := range n {
		if views > 4*24 {
			t.Errorf("session %s lasted %v", s, time.Duration(views)*15*time.Minute)
		}
	}
}

// Events of a sender that gives no session id are grouped per visitor, by the same 30 minutes
// as everybody's, not all in one session (#53).
func TestFullModeWithoutSessionID(t *testing.T) {
	c := newClock(time.UTC, 10, 0)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(NewPrivate(time.UTC, c.now)))
	view := func(anon string) {
		if w := post(h, `{"s":"s1","t":"pageview","a":"`+anon+`","u":"https://example.com/"}`); w.Code != http.StatusNoContent {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	view("a1")
	view("a2")
	c.add(20 * time.Minute)
	view("a1")
	c.add(time.Hour)
	view("a1")
	ss := stored(t, st, "session_id")
	if ss[0] == "" || ss[0] == ss[1] || ss[0] != ss[2] || ss[0] == ss[3] {
		t.Errorf("sessions %q, want a1 and a2 apart, and a new one for a1 after an hour", ss)
	}
}
