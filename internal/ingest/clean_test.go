package ingest

import (
	"net/http"
	"strings"
	"testing"
)

// BUGS.md #127, #367: the previous page's address arrives whole as the referrer.
func TestReferrerStoredWithoutQueryOrFragment(t *testing.T) {
	for name, c := range map[string]struct{ r, want, host string }{
		"same site, secrets": {"https://example.com/cb?code=QUERYSECRET#access_token=FRAGSECRET", "https://example.com/cb", ""},
		"outside, query":     {"https://www.google.com/search?q=private+words", "https://www.google.com/search", "google.com"},
		"outside, bare":      {"https://news.example.org/", "https://news.example.org/", "news.example.org"},
		"userinfo":           {"https://jane:pw@partner.example/a%2Fb?x=1", "https://partner.example/a%2Fb", "partner.example"},
		"bare percent":       {"https://news.example.org/50%-off?t=SECRET#100%", "https://news.example.org/50%25-off", "news.example.org"},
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

// BUGS.md #368: an outbound click sends the link's whole href.
func TestOutboundURLStoredWithoutQueryOrFragment(t *testing.T) {
	st, h := setup(t)
	for _, mode := range []string{"f", "p"} {
		body := `{"s":"s1","t":"outbound","m":"` + mode + `","a":"anon-1","ss":"sess-1","u":"https://example.com/pricing","d":{"url":"https://partner.example/pay?email=jane.outbound@example.com&token=OUTTOKEN123#step-2"}}`
		if w := post(h, body); w.Code != http.StatusNoContent {
			t.Fatalf("mode %s: status %d", mode, w.Code)
		}
	}
	// other events keep a prop called url as it is
	post(h, `{"s":"s1","t":"event","n":"Shared","a":"anon-1","ss":"sess-1","u":"https://example.com/","d":{"url":"https://example.com/p?id=5"}}`)
	if n := rows(t, st); n != 3 {
		t.Fatalf("rows = %d, want 3", n)
	}
	rs, err := st.DB().Query(`SELECT type, props FROM events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	for rs.Next() {
		var typ, props string
		if err := rs.Scan(&typ, &props); err != nil {
			t.Fatal(err)
		}
		want := `{"url":"https://partner.example/pay"}`
		if typ == "event" {
			want = `{"url":"https://example.com/p?id=5"}`
		}
		if props != want {
			t.Errorf("%s props = %s, want %s", typ, props, want)
		}
		if typ == "outbound" && (strings.Contains(props, "OUTTOKEN123") || strings.Contains(props, "jane.outbound")) {
			t.Errorf("secret stored: %s", props)
		}
	}
}

// An outbound event with odd props is still judged by the usual rules.
func TestOutboundOddProps(t *testing.T) {
	st, h := setup(t)
	for body, want := range map[string]int{
		`{"s":"s1","t":"outbound","a":"anon-1","u":"https://example.com/","d":{"url":{"a":1}}}`: http.StatusBadRequest, // not flat
		`{"s":"s1","t":"outbound","a":"anon-1","u":"https://example.com/","d":{"url":5}}`:       http.StatusNoContent,
		`{"s":"s1","t":"outbound","a":"anon-1","u":"https://example.com/"}`:                     http.StatusNoContent,
	} {
		if w := post(h, body); w.Code != want {
			t.Errorf("%s: status %d, want %d", body, w.Code, want)
		}
	}
	if n := rows(t, st); n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
}

// Browsers leave a % that starts no escape as it is, in a path and in a fragment.
// url.Parse refuses such an address; the destination must not be lost for that.
func TestCleanURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://shop.example/50%":                        "https://shop.example/50%25",
		"https://shop.example/50%-off":                    "https://shop.example/50%25-off",
		"https://shop.example/50%-off?t=SECRET":           "https://shop.example/50%25-off",
		"https://shop.example/a#100%":                     "https://shop.example/a",
		"https://shop.example/a?q=100%#x%":                "https://shop.example/a",
		"https://shop.example/%E0%A4%A/caf%C3%A9%2Fx%zz%": "https://shop.example/%E0%A4%25A/caf%C3%A9%2Fx%25zz%25",
		"https://jane:p%w@shop.example/50%":               "https://shop.example/50%25",
		"https://shop.example:8443/a%20b":                 "https://shop.example:8443/a%20b",
		"https://shop.example":                            "https://shop.example",
		"https://shop.example?t=SECRET":                   "https://shop.example",
		"https://jane:pw@":                                "",
		"https://sh op.example/a":                         "", // not an address
		"mailto:jane@shop.example":                        "",
		"/50%?t=SECRET":                                   "",
		"":                                                "",
	} {
		if got := cleanURL(in); got != want {
			t.Errorf("cleanURL(%q) = %q, want %q", in, got, want)
		}
	}
}
