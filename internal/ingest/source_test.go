package ingest

import (
	"testing"
	"time"

	"trail/internal/enrich"
	"trail/internal/query"
	"trail/internal/sites"
	"trail/internal/store"
)

// BUGS.md #46, through the handler: the same two campaign clicks count the same
// in the default (private) mode as in full mode.
func TestPrivateSessionsFollowTheSource(t *testing.T) {
	pv := func(url, ref string) string {
		return `{"s":"s1","t":"pageview","m":"p","u":"` + url + `","r":"` + ref + `"}`
	}
	for name, c := range map[string]struct {
		views    [][2]string // page URL, referrer
		sessions int
	}{
		"two campaigns": {[][2]string{
			{"https://example.com/?utm_source=google&utm_campaign=a", ""},
			{"https://example.com/?utm_source=facebook&utm_campaign=b", ""}}, 2},
		"one campaign, then inside pages": {[][2]string{
			{"https://example.com/?utm_source=google", ""},
			{"https://example.com/pricing", "https://example.com/?utm_source=google"},
			{"https://example.com/?utm_source=google", "https://example.com/pricing"}}, 1},
		"back from another site": {[][2]string{
			{"https://example.com/", "https://news.example.org/"},
			{"https://example.com/pricing", "https://example.com/"},
			{"https://example.com/", "https://www.bing.com/"}}, 2},
		"own subdomain and www are not outside": {[][2]string{
			{"https://example.com/", ""},
			{"https://example.com/docs", "https://blog.example.com/post"},
			{"https://example.com/x", "https://www.example.com/"}}, 1},
		"same outside site twice": {[][2]string{
			{"https://example.com/", "https://news.example.org/a"},
			{"https://example.com/", "https://news.example.org/b"}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			st, h := setup(t)
			for _, v := range c.views {
				if w := post(h, pv(v[0], v[1])); w.Code != 204 {
					t.Fatalf("status %d", w.Code)
				}
			}
			visitors, sessions, n := visits(t, st)
			if visitors != 1 || sessions != c.sessions || n != len(c.views) {
				t.Errorf("visitors=%d sessions=%d rows=%d, want 1, %d, %d", visitors, sessions, n, c.sessions, len(c.views))
			}
		})
	}
}

// A site registered with its www host: referrers are kept without "www.", and
// the site's own pages must still not look like an outside source.
func TestPrivateSessionsOfAWwwSite(t *testing.T) {
	st, reg := newRegistry(t, map[string]string{"s1": "www.example.com"})
	if _, err := reg.Update(sites.Site{ID: "s1", Domain: "www.example.com", Origins: []string{"app.example.com"}}); err != nil {
		t.Fatal(err)
	}
	geo, err := enrich.OpenGeo("")
	if err != nil {
		t.Fatal(err)
	}
	h := New(st, geo, reg)
	for _, v := range [][3]string{ // Origin, page URL, referrer
		{"https://www.example.com", "https://www.example.com/?utm_source=google", ""},
		{"https://app.example.com", "https://app.example.com/login", "https://www.example.com/"},
		{"https://www.example.com", "https://www.example.com/pricing", "https://app.example.com/login"},
	} {
		if w := postFrom(h, `{"s":"s1","t":"pageview","m":"p","u":"`+v[1]+`","r":"`+v[2]+`"}`, map[string]string{"Origin": v[0]}); w.Code != 204 {
			t.Fatalf("%s: status %d", v[1], w.Code)
		}
	}
	if visitors, sessions, n := visits(t, st); visitors != 1 || sessions != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3", visitors, sessions, n)
	}
}

// The npm package sends the landing page after the page the visitor had moved on to when the tracker loaded, and a
// refused pageview comes again after later ones. Such a page is where the visit began: it gives the session its
// source and does not start another.
func TestLateLandingPageBelongsToTheVisit(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	c.add(time.Minute)
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/pricing","r":"https://news.example.org/"`)
	b.post(t, `"t":"pageview","m":"p","c":2000,"u":"https://example.com/?utm_source=google","r":"https://news.example.org/"`)
	c.add(time.Minute)
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=google"`) // the same campaign: still that visit
	if v, s, n := visits(t, st); v != 1 || s != 1 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 1, 3", v, s, n)
	}
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=facebook"`)
	if _, s, _ := visits(t, st); s != 2 {
		t.Errorf("sessions=%d after another campaign, want 2", s)
	}
}

// Events that are not pageviews never start a session by their address.
func TestPrivateEventsDoNotSplitBySource(t *testing.T) {
	st, h := setup(t)
	post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/"}`)
	post(h, `{"s":"s1","t":"event","m":"p","n":"x","u":"https://example.com/?utm_source=google","r":"https://www.bing.com/"}`)
	if _, sessions, _ := visits(t, st); sessions != 1 {
		t.Errorf("sessions=%d, want 1", sessions)
	}
}

// A hosted checkout sends the visitor back in the middle of a visit. By the rule above the
// return page starts a new session, as it always did in full mode, and the checkout's host
// shows up as a source. Revenue is credited to the visitor's first source, so the purchase
// made on the return page stays with the campaign that brought the visitor.
func TestReturnFromACheckoutKeepsTheRevenueWithTheCampaign(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=google"`)
	c.add(time.Minute)
	b.k = ""
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/thanks","r":"https://checkout.stripe.com/c/pay"`)
	b.post(t, `"t":"event","m":"p","n":"Purchase","d":{"amount":49},"u":"https://example.com/thanks"`)
	if v, s, n := visits(t, st); v != 1 || s != 2 || n != 3 {
		t.Fatalf("visitors=%d sessions=%d rows=%d, want 1, 2, 3", v, s, n)
	}
	p := query.Params{Site: "s1", Env: "all", From: c.now().Add(-time.Hour).UnixMilli(), To: c.now().Add(time.Hour).UnixMilli(), TZ: time.UTC, Now: c.now()}
	rows, err := query.RevenueBreakdown(st.DB(), p, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Key != "google" || rows[0].RevenueMinor != 4900 {
		t.Errorf("revenue by source = %+v, want all 4900 under google", rows)
	}
	sess, _, err := query.Sessions(st.DB(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(sess) != 2 || sess[0].Source != "checkout.stripe.com" || sess[0].RevenueMinor != 4900 || sess[1].Source != "google" {
		t.Errorf("sessions = %+v, want the return from checkout.stripe.com with the purchase, then google", sess)
	}
}

// revenueBySource is the Revenue by source table for the hour around the clock.
func revenueBySource(t *testing.T, c *clock, st *store.Store) []query.RevenueRow {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	p := query.Params{Site: "s1", Env: "all", From: c.now().Add(-2 * time.Hour).UnixMilli(), To: c.now().Add(time.Hour).UnixMilli(), TZ: time.UTC, Now: c.now()}
	rows, err := query.RevenueBreakdown(st.DB(), p, "source")
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// The usual way to sign in on a default-mode site: land from a campaign, go to an outside
// login provider, come back and be identified. The return page begins a new session (the rule
// above), so its token names that session only. The landing page is part of the same visit and
// must move to the person too, or they are two visitors and the purchase is credited to the
// login host (BUGS.md #35, #123).
func TestSignInThroughAnOutsideProviderKeepsOneVisitorAndTheCampaign(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
	c.add(time.Minute)
	b.k = "" // a new load: the page has no token yet
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/welcome","r":"https://accounts.google.com/"`)
	b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"identify","uid":"u42","u":"https://example.com/welcome"`)
	b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","uid":"u42","t":"event","n":"Purchase","d":{"amount":49},"u":"https://example.com/welcome"`)
	// two sessions, as in full mode: the campaign landing, and the return from the provider
	if v, s, n := visits(t, st); v != 1 || s != 2 || n != 4 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 2, 4", v, s, n)
	}
	var anon, sess string
	if err := st.DB().QueryRow(`SELECT anon_id, session_id FROM events WHERE utm_source='newsletter'`).Scan(&anon, &sess); err != nil {
		t.Fatal(err)
	}
	if anon != "anon-new" || sess == "sess-new" {
		t.Errorf("landing pageview is (%s, %s), want it under anon-new in its own session", anon, sess)
	}
	if rows := revenueBySource(t, c, st); len(rows) != 1 || rows[0].Key != "newsletter" || rows[0].RevenueMinor != 4900 {
		t.Errorf("revenue by source = %+v, want all 4900 under newsletter", rows)
	}
}

// The same with a hosted checkout after the login, and a landing page that is still open in
// another tab: every session of the visit moves, and the time on the landing page with it.
func TestJoinTakesEverySessionOfTheVisit(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	first, b := &tab{h: h}, &tab{h: h}
	first.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
	c.add(time.Minute)
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/welcome","r":"https://accounts.google.com/"`)
	c.add(time.Minute)
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/thanks","r":"https://checkout.stripe.com/c/pay"`)
	b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"identify","uid":"u42","u":"https://example.com/thanks"`)
	c.add(time.Minute)
	first.post(t, `"t":"engage","m":"p","e":180000,"u":"https://example.com/"`) // an older tracker: still private
	c.add(time.Minute)
	// the landing tab follows the yes with its next event: full mode, and the token of its own page
	first.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"engage","e":240000,"u":"https://example.com/"`)
	if v, s, n := visits(t, st); v != 1 || s != 3 || n != 4 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 3, 4", v, s, n)
	}
	if ms := pageEngaged(t, st, `utm_source='newsletter' AND anon_id='anon-new'`); ms != 240000 {
		t.Errorf("landing engaged_ms=%d, want 240000", ms)
	}
}

// A single-page app: the pageview that begins the new session carries the token of the page
// before it (a route with its own utm_source).
func TestJoinTakesTheSessionBeforeACampaignRoute(t *testing.T) {
	c, st, h := lateHandler(t, 9, 0)
	b := &tab{h: h}
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
	c.add(time.Minute)
	b.post(t, `"t":"pageview","m":"p","u":"https://example.com/offer?utm_source=partner","r":"https://example.com/"`)
	b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"event","n":"Signup","u":"https://example.com/offer"`)
	if v, s, n := visits(t, st); v != 1 || s != 2 || n != 3 {
		t.Errorf("visitors=%d sessions=%d rows=%d, want 1, 2, 3", v, s, n)
	}
}

// What is not part of the visit stays where it is: a visit that ended (30 idle minutes) before
// the one in which the visitor said yes, and a session of the visit that somebody else behind
// the address was joined to before.
func TestJoinLeavesEarlierVisitsAndJoinedSessionsAlone(t *testing.T) {
	t.Run("an earlier visit", func(t *testing.T) {
		c, st, h := lateHandler(t, 9, 0)
		b := &tab{h: h}
		b.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
		c.add(45 * time.Minute)
		b.k = "" // a new load
		b.post(t, `"t":"pageview","m":"p","u":"https://example.com/welcome","r":"https://accounts.google.com/"`)
		b.post(t, `"m":"f","a":"anon-new","ss":"sess-new","t":"identify","uid":"u42","u":"https://example.com/welcome"`)
		if v, s, n := visits(t, st); v != 2 || s != 2 || n != 3 {
			t.Errorf("visitors=%d sessions=%d rows=%d, want 2, 2, 3: the visit of 45 minutes ago is not joined", v, s, n)
		}
	})
	t.Run("a session somebody else was joined to", func(t *testing.T) {
		c, st, h := lateHandler(t, 9, 0)
		x, y := &tab{h: h}, &tab{h: h}
		x.post(t, `"t":"pageview","m":"p","u":"https://example.com/?utm_source=newsletter"`)
		c.add(time.Minute)
		x.post(t, `"m":"f","a":"anon-x","ss":"sess-x","t":"event","n":"Signup","u":"https://example.com/"`) // X says yes
		c.add(time.Minute)
		y.post(t, `"t":"pageview","m":"p","u":"https://example.com/pricing"`) // Y, same address, after the yes: stays private
		c.add(time.Minute)
		y.k = ""
		y.post(t, `"t":"pageview","m":"p","u":"https://example.com/welcome","r":"https://accounts.google.com/"`)
		y.post(t, `"m":"f","a":"anon-y","ss":"sess-y","t":"identify","uid":"u7","u":"https://example.com/welcome"`)
		if err := st.Flush(); err != nil {
			t.Fatal(err)
		}
		var landing, pricing, welcome string
		for path, dst := range map[string]*string{"/": &landing, "/pricing": &pricing, "/welcome": &welcome} {
			if err := st.DB().QueryRow(`SELECT anon_id FROM events WHERE type='pageview' AND path=?`, path).Scan(dst); err != nil {
				t.Fatal(err)
			}
		}
		if landing != "anon-x" || welcome != "anon-y" {
			t.Errorf("landing is under %s and /welcome under %s, want anon-x and anon-y", landing, welcome)
		}
		if pricing == "anon-x" || pricing == "anon-y" {
			t.Errorf("/pricing, opened in a session that was joined to X, moved to %s", pricing)
		}
	})
}
