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
	many := map[string]any{}
	for i := range maxProps {
		many[fmt.Sprint("k", i)] = strings.Repeat("v", 2000)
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
		{"too much together", many, 400, nil},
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
