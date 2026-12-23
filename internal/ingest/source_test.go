package ingest

import (
	"testing"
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

// Events that are not pageviews never start a session by their address.
func TestPrivateEventsDoNotSplitBySource(t *testing.T) {
	st, h := setup(t)
	post(h, `{"s":"s1","t":"pageview","m":"p","u":"https://example.com/"}`)
	post(h, `{"s":"s1","t":"event","m":"p","n":"x","u":"https://example.com/?utm_source=google","r":"https://www.bing.com/"}`)
	if _, sessions, _ := visits(t, st); sessions != 1 {
		t.Errorf("sessions=%d, want 1", sessions)
	}
}
