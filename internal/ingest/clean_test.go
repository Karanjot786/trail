package ingest

import (
	"net/http"
	"testing"
)

// BUGS.md #127, #367: the previous page's address arrives whole as the referrer.
func TestReferrerStoredWithoutQueryOrFragment(t *testing.T) {
	for name, c := range map[string]struct{ r, want, host string }{
		"same site, secrets": {"https://example.com/cb?code=QUERYSECRET#access_token=FRAGSECRET", "https://example.com/cb", ""},
		"outside, query":     {"https://www.google.com/search?q=private+words", "https://www.google.com/search", "google.com"},
		"outside, bare":      {"https://news.example.org/", "https://news.example.org/", "news.example.org"},
		"userinfo":           {"https://jane:pw@partner.example/a%2Fb?x=1", "https://partner.example/a%2Fb", "partner.example"},
		"app":                {"android-app://com.google.android.gm/", "android-app://com.google.android.gm/", "com.google.android.gm"},
		"not a URL":          {"token=abc", "", ""},
		"none":               {"", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			st, h := setup(t)
			for _, mode := range []string{"f", "p"} {
				body := `{"s":"s1","t":"pageview","m":"` + mode + `","a":"anon-1","ss":"sess-1","u":"https://example.com/home","r":"` + c.r + `"}`
				if w := post(h, body); w.Code != http.StatusNoContent {
					t.Fatalf("mode %s: status %d", mode, w.Code)
				}
			}
			rows(t, st)
			rs, err := st.DB().Query(`SELECT referrer_url, referrer_host FROM events`)
			if err != nil {
				t.Fatal(err)
			}
			defer rs.Close()
			for rs.Next() {
				var u, host string
				if err := rs.Scan(&u, &host); err != nil {
					t.Fatal(err)
				}
				if u != c.want || host != c.host {
					t.Errorf("stored referrer_url=%q host=%q, want %q and %q", u, host, c.want, c.host)
				}
			}
		})
	}
}

// Campaign tags come from the page's own address and must survive.
func TestCampaignTagsStillStored(t *testing.T) {
	st, h := setup(t)
	post(h, `{"s":"s1","t":"pageview","a":"anon-1","ss":"sess-1","u":"https://example.com/l?utm_source=news&utm_medium=email&utm_campaign=june&utm_term=t&utm_content=c#frag","r":"https://mail.example.net/inbox?msg=1"}`)
	rows(t, st)
	var got string
	if err := st.DB().QueryRow(`SELECT utm_source||'|'||utm_medium||'|'||utm_campaign||'|'||utm_term||'|'||utm_content||'|'||referrer_host||'|'||path FROM events`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "news|email|june|t|c|mail.example.net|/l" {
		t.Errorf("stored %q", got)
	}
}
