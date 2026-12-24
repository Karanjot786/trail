package ingest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

// postEvent sends one event with the given fields over a plain pageview.
func postEvent(t *testing.T, h http.Handler, ev map[string]any, hdr map[string]string) int {
	t.Helper()
	for k, v := range map[string]any{"s": "s1", "t": "pageview", "a": "anon-1", "ss": "sess-1", "u": "https://example.com/"} {
		if _, ok := ev[k]; !ok {
			ev[k] = v
		}
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"Origin": "https://example.com"}
	for k, v := range hdr {
		all[k] = v
	}
	return postFrom(h, string(b), all).Code
}

// A real visit with an absurdly long URL, referrer or label is kept, shortened.
func TestLongFieldsAreShortened(t *testing.T) {
	st, h := setup(t)
	long := func(n int) string { return strings.Repeat("ł", n/2) } // two bytes a letter, so a cut can fall inside one
	u := "https://example.com/x" + url.PathEscape(long(3000)) + "?pad=" + strings.Repeat("p", 5000)
	for _, k := range []string{"source", "medium", "campaign", "term", "content"} {
		u += "&utm_" + k + "=a" + url.QueryEscape(long(600))
	}
	code := postEvent(t, h, map[string]any{
		"t": "event", "u": u, "r": "https://www.google.com/" + long(3000), "rt": "x" + long(3000), "n": "x" + long(3000), "env": "x" + long(500),
	}, map[string]string{"User-Agent": strings.Repeat("Z", 5000) + "/1.0"})
	if code != http.StatusNoContent {
		t.Fatalf("status %d, want 204: a visit must not be lost for its length", code)
	}
	if n := rows(t, st); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	for col, limit := range map[string]int{"path": maxURL, "route": maxURL, "referrer_url": maxURL, "name": maxName, "env": maxLabel, "browser": maxLabel,
		"utm_source": maxUTM, "utm_medium": maxUTM, "utm_campaign": maxUTM, "utm_term": maxUTM, "utm_content": maxUTM} {
		var got string
		if err := st.DB().QueryRow("SELECT " + col + " FROM events").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if len(got) > limit || len(got) < limit-1 {
			t.Errorf("%s: %d bytes, want %d", col, len(got), limit)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: cut inside a character", col)
		}
	}
	// The referrer's site and the campaign come from the whole URL, not from the cut one.
	var ref, src string
	if err := st.DB().QueryRow(`SELECT referrer_host, utm_source FROM events`).Scan(&ref, &src); err != nil {
		t.Fatal(err)
	}
	if ref != "google.com" || !strings.HasPrefix(src, "ał") {
		t.Errorf("ref_host %q, utm_source %.10q", ref, src)
	}
}

// Bytes that are not text at all must not empty the field.
func TestClipNotUTF8(t *testing.T) {
	if got := clip(strings.Repeat("\x80", 50), 10); len(got) < 7 {
		t.Errorf("clip kept %d bytes, want 7 to 10", len(got))
	}
}

func TestOrdinaryFieldsAreUntouched(t *testing.T) {
	st, h := setup(t)
	path, name := "/"+strings.Repeat("a", maxURL-1), strings.Repeat("ł", 200) // a goal may match 200 characters
	val := strings.Repeat("v", maxPropValue)
	if c := postEvent(t, h, map[string]any{"t": "event", "u": "https://example.com" + path, "n": name, "uid": strings.Repeat("u", maxUID), "d": map[string]any{"k": val, "n": 1.5, "b": true, "z": nil}}, nil); c != http.StatusNoContent {
		t.Fatal(c)
	}
	rows(t, st)
	var gp, gn, uid, props string
	if err := st.DB().QueryRow(`SELECT path, name, user_id, props FROM events`).Scan(&gp, &gn, &uid, &props); err != nil {
		t.Fatal(err)
	}
	if gp != path || gn != name || len(uid) != maxUID || props != `{"b":true,"k":"`+val+`","n":1.5,"z":null}` {
		t.Errorf("changed: path %d, name %d, uid %d, props %.60s", len(gp), len(gn), len(uid), props)
	}
}

// Two long ids can start alike (signed tokens do), so a cut could merge two
// people. Such an id is never stored; the visit itself is.
func TestLongUserIDIsNotStored(t *testing.T) {
	st, h := setup(t)
	uid := strings.Repeat("u", maxUID+1)
	if c := postEvent(t, h, map[string]any{"uid": uid}, nil); c != http.StatusNoContent {
		t.Fatalf("pageview: %d, want 204", c)
	}
	if c := postEvent(t, h, map[string]any{"t": "identify", "uid": uid}, nil); c != http.StatusBadRequest {
		t.Fatalf("identify: %d, want 400", c)
	}
	if n := rows(t, st); n != 1 {
		t.Fatalf("rows = %d, want the pageview only", n)
	}
	var got string
	if err := st.DB().QueryRow(`SELECT user_id FROM events`).Scan(&got); err != nil || got != "" {
		t.Fatalf("user_id %.20q %v, want empty", got, err)
	}
}

func TestPropLimits(t *testing.T) {
	numbers := map[string]json.RawMessage{"currency": json.RawMessage(`"USD"`)}
	for i := range 9 {
		numbers[fmt.Sprint("k", i)] = json.RawMessage(strings.Repeat("1", 1000))
	}
	for _, tt := range []struct {
		name  string
		d     any
		code  int
		check func(map[string]any) bool
	}{
		{"long value", map[string]any{"url": "https://o.example/" + strings.Repeat("ł", 3000), "plan": "pro"}, 204, func(m map[string]any) bool {
			s := m["url"].(string)
			return len(s) <= maxPropValue && len(s) >= maxPropValue-1 && !strings.ContainsRune(s, utf8.RuneError) && m["plan"] == "pro"
		}},
		{"long escapes", json.RawMessage(`{"k":"` + strings.Repeat(`\ud83d\ude00`, 300) + `"}`), 204, func(m map[string]any) bool {
			return m["k"] == strings.Repeat("😀", maxPropValue/4)
		}},
		{"long key", map[string]any{strings.Repeat("k", maxPropKey+1): 1}, 400, nil},
		{"long number", json.RawMessage(`{"k":` + strings.Repeat("1", maxPropValue+1) + `}`), 400, nil},
		{"too much that is not text", numbers, 400, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, h := setup(t)
			if c := postEvent(t, h, map[string]any{"t": "event", "n": "x", "d": tt.d}, nil); c != tt.code {
				t.Fatalf("status %d, want %d", c, tt.code)
			}
			if n := rows(t, st); (n == 1) != (tt.code == 204) {
				t.Fatalf("rows = %d", n)
			}
			if tt.check == nil {
				return
			}
			var props string
			if err := st.DB().QueryRow(`SELECT props FROM events`).Scan(&props); err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(props), &m); err != nil || !tt.check(m) {
				t.Errorf("props %.80s (%v)", props, err)
			}
		})
	}
}

// Properties that are too large together lose text, longest first, and never the
// event: a purchase must keep its amount.
func TestLargePropsAreShortenedTogether(t *testing.T) {
	// texts returns a purchase with n more text properties of the given value.
	texts := func(n int, val string) map[string]any {
		d := map[string]any{"amount": 49, "currency": "EUR", "gift": true, "note": nil, "sku": strings.Repeat("s", 60)}
		for i := range n {
			d[fmt.Sprintf("text%02d", i)] = val
		}
		return d
	}
	longKeys := map[string]any{"amount": 49, "currency": "EUR"}
	for i := range maxProps - 2 {
		longKeys[fmt.Sprintf("%0*d", maxPropKey, i)] = strings.Repeat("v", 2000)
	}
	escaped := texts(8, "")
	for i := range 8 {
		// Some clients write every letter outside ASCII as a \u escape.
		escaped[fmt.Sprintf("text%02d", i)] = json.RawMessage(`"` + strings.Repeat(`\u0928`, 300) + `"`)
	}
	for _, tt := range []struct {
		name  string
		d     map[string]any
		whole bool // it fits, so nothing may be cut
	}{
		{"15 Hindi texts", texts(15, strings.Repeat("न", 160)), true},
		{"15 longer Hindi texts", texts(15, strings.Repeat("न", 300)), false},
		{"8 long texts", texts(8, strings.Repeat("v", 1200)), false},
		{"15 texts", texts(15, strings.Repeat("v", 900)), false},
		{"angle brackets", texts(2, strings.Repeat("<", 900)), true},
		{"control characters", texts(15, strings.Repeat("\x01", 500)), false},
		{"escaped letters", escaped, true},
		{"long names", longKeys, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, h := setup(t)
			if c := postEvent(t, h, map[string]any{"t": "event", "n": "purchase", "d": tt.d}, nil); c != http.StatusNoContent {
				t.Fatalf("status %d, want 204: the purchase is lost", c)
			}
			rows(t, st)
			var props, currency string
			var amount float64
			if err := st.DB().QueryRow(`SELECT props, json_extract(props,'$.amount'), json_extract(props,'$.currency') FROM events`).Scan(&props, &amount, &currency); err != nil {
				t.Fatal(err)
			}
			if amount != 49 || currency != "EUR" {
				t.Errorf("amount %v %q, want 49 EUR", amount, currency)
			}
			if len(props) > maxPropsSize || !utf8.ValidString(props) {
				t.Errorf("stored %d bytes (valid UTF-8: %v), want at most %d", len(props), utf8.ValidString(props), maxPropsSize)
			}
			if !tt.whole && len(props) < maxPropsSize-500 {
				t.Errorf("stored %d bytes: cut more than needed", len(props))
			}
			// Compare with what was sent, as a reader of the database sees it.
			b, _ := json.Marshal(tt.d)
			var sent, got map[string]any
			if err := json.Unmarshal(b, &sent); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(props), &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(sent) {
				t.Errorf("%d properties, want %d", len(got), len(sent))
			}
			for k, want := range sent {
				w, long := want.(string)
				g, _ := got[k].(string)
				if tt.whole || !long || len(w) <= minPropValue {
					if got[k] != want {
						t.Errorf("%.10s changed: %.40v", k, got[k])
					}
				} else if len(g) < minPropValue-3 || !strings.HasPrefix(w, g) {
					t.Errorf("%.10s: %d bytes, not a start of what was sent", k, len(g))
				}
			}
		})
	}
}

// Reading time is joined to its pageview by path, so both must be cut alike.
func TestLongPathStillGetsItsReadingTime(t *testing.T) {
	st, h := setup(t)
	u := "https://example.com/" + strings.Repeat("a", 5000)
	postEvent(t, h, map[string]any{"u": u}, nil)
	postEvent(t, h, map[string]any{"t": "engage", "u": u, "e": 4000}, nil)
	if n := rows(t, st); n != 1 {
		t.Fatalf("rows = %d, want the engage folded into its pageview", n)
	}
	var ms int
	if err := st.DB().QueryRow(`SELECT engaged_ms FROM events`).Scan(&ms); err != nil || ms != 4000 {
		t.Fatalf("engaged_ms %d %v", ms, err)
	}
}
