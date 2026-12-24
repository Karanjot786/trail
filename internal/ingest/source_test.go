package ingest

import (
	"testing"
	"time"

	"trail/internal/enrich"
	"trail/internal/query"
	"trail/internal/sites"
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
