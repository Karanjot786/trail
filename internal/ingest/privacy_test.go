package ingest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"trail/internal/enrich"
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

// Spaces around a user id do not make another person, and control characters are no id (#51).
func TestUserIDIsCleaned(t *testing.T) {
	st, h := setup(t)
	identify := func(uid string) int {
		return postEvent(t, h, map[string]any{"s": "s1", "t": "identify", "a": "a1", "ss": "x1", "uid": uid, "u": "https://example.com/"}, nil)
	}
	if code := identify(" user 1\t"); code != http.StatusNoContent {
		t.Errorf("padded id: %d", code)
	}
	for _, bad := range []string{"   ", "user\n1", "user\x00"} {
		if code := identify(bad); code != http.StatusBadRequest {
			t.Errorf("identify %q: %d, want 400", bad, code)
		}
	}
	// On other events the visit counts, as nobody known.
	postEvent(t, h, map[string]any{"s": "s1", "t": "pageview", "a": "a1", "ss": "x1", "uid": "user\n1", "u": "https://example.com/"}, nil)
	if got := strings.Join(stored(t, st, "user_id"), "|"); got != "user 1|" {
		t.Errorf("stored %q", got)
	}
}

// The site's own hosts are not a source: a visitor who comes from app.example.com to
// example.com did not arrive from outside (#40). A wildcard origin such as *.vercel.app also covers
// other people's sites, so it makes no host the site's own; nor does localhost. A subdomain that is
// a website of its own in Trail is a source.
func TestOwnHostsAreNoReferrer(t *testing.T) {
	st, reg := newRegistry(t, map[string]string{"s1": "example.com", "w": "www.shop.test", "docs": "www.docs.example.com"})
	if _, err := reg.Update("s1", nil, &[]string{"example.org", "*.vercel.app"}); err != nil {
		t.Fatal(err)
	}
	geo, err := enrich.OpenGeo("")
	if err != nil {
		t.Fatal(err)
	}
	h := New(st, geo, reg)
	for _, c := range [][3]string{
		{"s1", "https://example.com/", "https://app.example.com/a"},
		{"s1", "https://app.example.com/", "https://www.example.com/a"},
		{"w", "https://cart.www.shop.test/", "https://www.shop.test/a"},
		{"s1", "https://example.com/", "https://www.example.org/a"},
		{"s1", "https://example.com/", "https://notexample.com/a"},
		{"s1", "https://example.com/", "https://friends-blog.vercel.app/links"},
		{"s1", "https://example.com/", "http://localhost:3000/"},
		{"s1", "https://example.com/", "https://www.docs.example.com/a"},
		{"docs", "https://www.docs.example.com/", "https://example.com/a"},
	} {
		postEvent(t, h, map[string]any{"s": c[0], "t": "pageview", "a": "a1", "ss": "x1", "u": c[1], "r": c[2]},
			map[string]string{"Origin": strings.TrimSuffix(c[1], "/")})
	}
	if got := strings.Join(stored(t, st, "referrer_host"), "|"); got != "||||notexample.com|friends-blog.vercel.app|localhost|docs.example.com|example.com" {
		t.Errorf("referrer hosts %q", got)
	}
}

// Emails, signed tokens and Java session ids in an address are not stored (#387).
func TestAddressesAreMasked(t *testing.T) {
	st, h := setup(t)
	for _, u := range []string{
		"https://example.com/unsubscribe/jane@example.com",
		"https://example.com/unsubscribe/jane%40example.com/ok",
		"https://example.com/reset/eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiI0MiJ9.c2lnbmF0dXJl",
		"https://example.com/#/invite/jane@example.com",
		"https://example.com/cart;jsessionid=0A1B2C?x=1",
		"https://example.com/@jane", "https://example.com/@jane@mastodon.social", "https://example.com/pkg/react@18.2.0/a.b",
		"https://example.com/docs/jquery@3.6.0.min.js", "https://example.com/u/jane@163.com",
		"https://example.com/img/logo@2x.png", "https://example.com/u/jane@2x.com",
	} {
		postEvent(t, h, map[string]any{"s": "s1", "t": "pageview", "a": "a1", "ss": "x1", "u": u, "rt": "", "r": u}, nil)
	}
	want := "/unsubscribe/[email]|/unsubscribe/[email]/ok|/reset/[token]|/#/invite/[email]|/cart|/@jane|/@jane@mastodon.social|/pkg/react@18.2.0/a.b|/docs/jquery@3.6.0.min.js|/u/[email]|/img/logo@2x.png|/u/[email]"
	for _, col := range []string{"path", "route"} {
		if got := strings.Join(stored(t, st, col), "|"); got != want {
			t.Errorf("%s:\n got %s\nwant %s", col, got, want)
		}
	}
	for _, r := range stored(t, st, "referrer_url") {
		if strings.Contains(r, "jane@example") || strings.Contains(r, "jane%40example") || strings.Contains(r, "eyJ") || strings.Contains(r, "0A1B2C") {
			t.Errorf("referrer %s", r)
		}
	}
	postEvent(t, h, map[string]any{"s": "s1", "t": "outbound", "a": "a1", "ss": "x1", "u": "https://example.com/", "d": map[string]any{"url": "https://lists.example.net/leave/jane@example.com"}}, nil)
	if p := stored(t, st, "props"); p[len(p)-1] != `{"url":"https://lists.example.net/leave/[email]"}` {
		t.Errorf("outbound link %s", p[len(p)-1])
	}
}
