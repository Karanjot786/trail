package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"trail/internal/auth"
	"trail/internal/query"
)

// Every refused request says what is wrong with it, by the parameter's name (#290).
func TestErrorsNameTheParameter(t *testing.T) {
	h := setup(t)
	w := send(h, "POST", "/api/funnels", `{"site":"s","name":"F","windowMs":3600000,"steps":[{"kind":"page","match":"/"},{"kind":"page","match":"/x"}]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("funnel: %d %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		method, url, body string
		code              int
		want              string
	}{
		{"GET", "/api/journey?site=s", "", 400, "person is required"},
		{"GET", "/api/events/detail?site=s", "", 400, "name is required"},
		{"GET", "/api/funnels/1/dropoff?site=s", "", 400, "step must be"},
		{"GET", "/api/funnels/1/dropoff?site=s&step=x", "", 400, "step must be"},
		{"GET", "/api/funnels/abc/report?site=s", "", 400, "id in the path"},
		{"GET", "/api/goals/0/detail?site=s", "", 400, "id in the path"},
		{"DELETE", "/api/goals/abc?site=s", "", 400, "id in the path"},
		{"DELETE", "/api/notes/abc?site=s", "", 400, "id in the path"},
		{"GET", "/api/paths?site=s&goal=abc", "", 400, "goal must be"},
		{"GET", "/api/paths?site=s", "", 400, "goal must be"},
		{"GET", "/api/visitors?site=s&sort=zzz", "", 400, "sort"},
		{"GET", "/api/stats?site=s&tz=Local", "", 400, "bad tz"},
		{"GET", "/api/sites/nope/check", "", 404, "site not found"},
		{"GET", "/api/sites/nope/export", "", 404, "site not found"},
		{"GET", "/api/sites/nope/status", "", 404, "site not found"},
		{"GET", "/api/goals?site=s&format=csv", "", 400, "format"},
		{"GET", "/api/funnels?site=s&format=csv", "", 400, "format"},
		{"GET", "/api/views?format=csv", "", 400, "format"},
		{"GET", "/api/sites?format=csv", "", 400, "format"},
		{"POST", "/api/goals", `{"site":"s","name":"G","kind":"page","match":"/"} {"site":"s"}`, 400, "after the JSON"},
		{"POST", "/api/goals", `{"site":"s","name":"G","kind":"page","match":"/"}]`, 400, "after the JSON"},
		{"POST", "/api/goals", `{"site":"s","nmae":"G"}`, 400, `"nmae"`},
		{"POST", "/api/goals", `{"site":7}`, 400, `"site"`},
		{"POST", "/api/goals", `{"site":`, 400, "not valid JSON"},
	} {
		w := send(h, c.method, c.url, c.body)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s %s %s: %d %q, want %d with %q", c.method, c.url, c.body, w.Code, strings.TrimSpace(w.Body.String()), c.code, c.want)
		}
	}
	var goals []query.Goal
	if err := json.Unmarshal(get(h, "/api/goals?site=s&format=json").Body.Bytes(), &goals); err != nil || len(goals) != 0 {
		t.Errorf("a refused body made a goal: %v %v", goals, err)
	}
	w = send(h, "POST", "/api/goals", `{"site":"s","name":"G","kind":"page","match":"/"}`+"\n ")
	if w.Code != http.StatusCreated || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("goal: %d, Content-Type %q, want 201 application/json", w.Code, w.Header().Get("Content-Type"))
	}
}

// limit and offset that are no such number are refused; a limit above 1000 is 1000 (#278).
func TestLimitAndOffsetMustBeNumbers(t *testing.T) {
	h := setup(t)
	for q, want := range map[string]string{"limit=0": "limit must be", "limit=-5": "limit must be", "limit=abc": "limit must be", "limit=1e9": "limit must be",
		"limit=-999999999999999999999": "limit must be", "offset=-1": "offset must be", "offset=x": "offset must be"} {
		if w := get(h, "/api/visitors?site=s&"+q); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	for _, q := range []string{"limit=", "offset=", "limit=5000", "limit=999999999999999999999", "offset=999999999999999999999", "limit=1&offset=0"} {
		if w := get(h, "/api/visitors?site=s&"+q); w.Code != http.StatusOK || w.Header().Get("X-Total-Count") != "1" {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
}

// The largest funnel that every field limit allows can be saved, however its text is encoded, and
// a body above the limit says so (#289).
func TestLargestFunnelFitsTheBodyLimit(t *testing.T) {
	h := setup(t)
	for name, char := range map[string]string{"utf-8": "日", "escaped": `\u65e5`, "escaped pairs": `\ud83d\ude00`} {
		step := fmt.Sprintf(`{"kind":"event","match":"%s","label":"%s"}`, strings.Repeat(char, 200), strings.Repeat(char, 60))
		body := `{"site":"s","name":"` + name + `","windowMs":86400000,"steps":[` + strings.TrimSuffix(strings.Repeat(step+",", 8), ",") + `]}`
		if w := send(h, "POST", "/api/funnels", body); w.Code != http.StatusCreated {
			t.Errorf("%s, %d bytes: %d %s", name, len(body), w.Code, w.Body)
		}
	}
	w := send(h, "POST", "/api/funnels", `{"site":"s","name":"`+strings.Repeat("x", 64<<10)+`"}`)
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "at most") {
		t.Errorf("64 KB: %d %s, want 413", w.Code, w.Body)
	}
}

// site=all on the summary works for a token of one site: it lists that site (#284). Every other
// route still refuses it.
func TestSummaryForAOneSiteToken(t *testing.T) {
	h := setup(t)
	as := func(url string) (int, string) {
		r := req(url)
		w := do(h, r.WithContext(auth.WithToken(r.Context(), auth.Token{ID: "t", Scope: "read", Site: "b"})))
		return w.Code, w.Body.String()
	}
	for _, u := range []string{"/api/sites/summary?site=all", "/api/sites/summary?site=b"} {
		code, body := as(u)
		if code != 200 || !strings.Contains(body, `"id":"b"`) || strings.Contains(body, `"id":"s"`) {
			t.Errorf("%s: %d %s, want site b only", u, code, body)
		}
	}
	if code, body := as("/api/sites/summary?site=s"); code != http.StatusForbidden {
		t.Errorf("another site: %d %s", code, body)
	}
	for _, u := range []string{"/api/stats?site=all", "/api/visitors?site=all", "/api/stats?site=s"} {
		if code, body := as(u); code == 200 {
			t.Errorf("%s: %d %s", u, code, body)
		}
	}
}

// breakdown and campaigns page with offset and count their rows; a list that cannot page or sort
// refuses to, instead of sending its first page again (#277).
func TestListsPageOrSayTheyCannot(t *testing.T) {
	s := testServer(t)
	h := s.routes()
	for i := range 5 {
		if _, err := s.db.Exec(`INSERT INTO events(site_id, ts, type, anon_id, session_id, path, utm_source, utm_campaign, env)
VALUES('s',?,'pageview',?,?,?,'mail',?,'production')`, s.now().UnixMilli()-1000, i, i, fmt.Sprintf("/p%d", i), fmt.Sprintf("c%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []string{"/api/breakdown?site=s&dim=path", "/api/campaigns?site=s"} {
		seen := map[string]bool{}
		for offset := 0; offset < 6; offset += 2 {
			w := get(h, fmt.Sprintf("%s&limit=2&offset=%d", u, offset))
			var rows []struct{ Key, Campaign string }
			if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || w.Header().Get("X-Total-Count") != "5" {
				t.Fatalf("%s from %d: %v, total %q: %s", u, offset, err, w.Header().Get("X-Total-Count"), w.Body)
			}
			for _, r := range rows {
				seen[r.Key+r.Campaign] = true
			}
		}
		if len(seen) != 5 {
			t.Errorf("%s: three pages of 2 hold %v, want 5 different rows", u, seen)
		}
		if w := get(h, u+"&sort=visits"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "sort works on") {
			t.Errorf("%s sorted: %d %s", u, w.Code, w.Body)
		}
	}
	for _, u := range []string{"/api/events?site=s", "/api/ai-referrals?site=s", "/api/goals/report?site=s", "/api/revenue/breakdown?site=s&dim=source"} {
		if w := get(h, u+"&limit=2"); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", u, w.Code, w.Body)
		}
		if w := get(h, u+"&offset=2"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "offset does not work here") {
			t.Errorf("%s, second page: %d %s", u, w.Code, w.Body)
		}
	}
}
