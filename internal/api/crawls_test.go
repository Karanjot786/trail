package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trail/internal/agents"
	"trail/internal/auth"
	"trail/internal/sites"
	"trail/internal/store"
)

func postCrawl(h http.Handler, tok auth.Token, query, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/crawls"+query, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-ndjson")
	r = r.WithContext(auth.WithToken(r.Context(), tok))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCrawlsEndpointLimits(t *testing.T) {
	h := setup(t)
	crawl := auth.Token{ID: "t", Name: "edge", Scope: "crawl", Site: "s"}
	line := `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":200}` + "\n"
	w := postCrawl(h, crawl, "", line+`{"ts":1795149300000,"ua":"Chrome","path":"/","status":200}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `{"accepted":2,"kept":1}`) {
		t.Fatalf("ok post: %d %s", w.Code, w.Body)
	}
	if w := postCrawl(h, crawl, "", strings.Repeat("x", maxCrawlBody+1)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("1 MiB + 1: %d", w.Code)
	}
	if w := postCrawl(h, crawl, "", strings.Repeat("{}\n", maxCrawlLines+1)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too many lines: %d", w.Code)
	}
	gone := auth.Token{ID: "g", Name: "old", Scope: "crawl", Site: "deleted"}
	if w := postCrawl(h, gone, "", line); w.Code != http.StatusForbidden {
		t.Errorf("unknown site token: %d", w.Code)
	}
	if w := postCrawl(h, crawl, "?site=b", line); w.Code != http.StatusForbidden {
		t.Errorf("other site: %d", w.Code)
	}
	if w := postCrawl(h, crawl, "", `{"ts":1,"ua":"x","path":"/","status":200,"extra":1}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", w.Code)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/crawls?site=s", strings.NewReader(line))
	r.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: %d", w.Code)
	}
}

// Records of a batch count once per site, also when they come again divided in another way; newest tells an importer
// where to go on.
func TestPostCrawlsBatchAndNewest(t *testing.T) {
	h := setup(t)
	post := func(site, id, from, query, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/crawls?site="+site+query, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-ndjson")
		if id != "" {
			r.Header.Set("X-Trail-Batch", id)
		}
		if from != "" {
			r.Header.Set("X-Trail-Batch-From", from)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	lines := func(paths string) string {
		var b strings.Builder
		for _, p := range paths {
			fmt.Fprintf(&b, `{"ts":1700000300000,"ua":"GPTBot/1.2","path":"/%c","status":200}`+"\n", p)
		}
		return b.String()
	}
	const id, id2, id3 = "0123456789abcdef", "f0123456789abcdef", "ff0123456789abcdef"
	for i, c := range []struct{ site, id, from, query, body, want string }{
		{"s", "", "", "&newest=1", "", `{"accepted":0,"kept":0,"newest":0}`},
		{"s", id, "", "", lines("a"), `{"accepted":1,"kept":1}`},
		{"s", id, "", "", lines("a"), `{"accepted":1,"kept":0,"repeats":1}`},
		{"b", id, "", "", lines("a"), `{"accepted":1,"kept":1}`},
		{"s", id2, "0", "", lines("abc"), `{"accepted":3,"kept":3}`},
		{"s", id2, "3", "", lines("de"), `{"accepted":2,"kept":2}`},
		{"s", id2, "3", "", lines("de"), `{"accepted":2,"kept":0,"repeats":2}`},
		// Sent again from the start, cut elsewhere, and longer than before.
		{"s", id2, "0", "", lines("ab"), `{"accepted":2,"kept":0,"repeats":2}`},
		{"s", id2, "2", "", lines("cdef"), `{"accepted":4,"kept":1,"repeats":3}`},
		{"s", id2, "0", "", lines("abcdefg"), `{"accepted":7,"kept":1,"repeats":6}`},
		// Another log that starts with the same record is not taken for the first.
		{"s", id3, "0", "", lines("abc"), `{"accepted":3,"kept":3}`},
		{"s", id3, "0", "", lines("axbyc"), `{"accepted":5,"kept":5}`},
		{"s", id3, "0", "", lines("axbyc"), `{"accepted":5,"kept":0,"repeats":5}`},
		{"s", "", "", "", lines("a"), `{"accepted":1,"kept":1}`},
		{"s", "", "", "&newest=1", "", `{"accepted":0,"kept":0,"newest":1700000300000}`},
	} {
		if w := post(c.site, c.id, c.from, c.query, c.body); w.Code != http.StatusAccepted || strings.TrimSpace(w.Body.String()) != c.want {
			t.Errorf("%d: %d %s, want %s", i, w.Code, w.Body, c.want)
		}
	}
	for _, bad := range [][2]string{{"short", ""}, {id, "-1"}, {id, "x"}} {
		if w := post("s", bad[0], bad[1], "", lines("a")); w.Code != http.StatusBadRequest {
			t.Errorf("batch %q from %q: %d", bad[0], bad[1], w.Code)
		}
	}
}

// relayRecorder records RelaySigned calls and verifies GPTBot from 192.0.2.1.
type relayRecorder struct {
	relays []string
	signed []agents.Signed
}

func (f *relayRecorder) Status() []agents.ListStatus { return []agents.ListStatus{} }

func (f *relayRecorder) VerifyCrawler(bot, ip string) (verified, checked bool) {
	return bot == "GPTBot" && ip == "192.0.2.1", bot == "GPTBot"
}

func (f *relayRecorder) RelaySigned(site, ip, ua string, s agents.Signed, hostOK func(string) bool) agents.Result {
	f.signed = append(f.signed, s)
	f.relays = append(f.relays, fmt.Sprintf("%s|%s|%s|%s|%v|%v", site, ip, s.Authority, s.SignatureAgent, hostOK(s.Authority), hostOK("evil.example")))
	if s.SignatureAgent == `"https://chatgpt.com"` && hostOK(s.Authority) {
		return agents.Result{ID: "chatgpt-agent", Via: agents.ViaSig}
	}
	return agents.Result{}
}

func setupAgents(t *testing.T) (http.Handler, *relayRecorder, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	fa := &relayRecorder{}
	return New(st.DB(), reg, time.UTC, WithAgents(fa)), fa, st.DB()
}

var crawlTok = auth.Token{ID: "t", Name: "edge", Scope: "crawl", Site: "s"}

func TestPostCrawlsV2Fields(t *testing.T) {
	h, _, db := setupAgents(t)
	line := `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":0,"ip":"192.0.2.1","host":"example.com","sa":"","si":"","sig":""}`
	if w := postCrawl(h, crawlTok, "", line); w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"kept":1`) {
		t.Fatalf("v2 line: %d %s", w.Code, w.Body)
	}
	var verified, status int
	if err := db.QueryRow(`SELECT verified, status FROM crawl_hits`).Scan(&verified, &status); err != nil || verified != 1 || status != 0 {
		t.Errorf("verified %d status %d %v", verified, status, err)
	}
	long := `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":200,"sig":"` + strings.Repeat("a", 5<<10) + `"}`
	w := postCrawl(h, crawlTok, "", line+"\n"+long)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "line 2: field too long") {
		t.Errorf("5 KB sig: %d %s", w.Code, w.Body)
	}
}

func TestPostCrawlsRelaysSigned(t *testing.T) {
	h, fa, db := setupAgents(t)
	signed := `{"ts":1795149300000,"ua":"Mozilla/5.0 Chrome/131","path":"/p","status":0,"ip":"203.0.113.9","host":"shop.example.com:443","sa":"\"https://chatgpt.com\"","si":"sig1=()","sig":"sig1=:AA==:"}`
	crawl := `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":200}`
	w := postCrawl(h, crawlTok, "", signed+"\n"+crawl)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `{"accepted":2,"kept":1}`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(fa.relays) != 1 || fa.relays[0] != `s|203.0.113.9|shop.example.com:443|"https://chatgpt.com"|true|false` {
		t.Errorf("relays %q", fa.relays)
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM crawl_hits WHERE path='/p'`).Scan(&n)
	if n != 0 {
		t.Error("a relayed agent navigation was stored as a crawl hit")
	}
}

func TestPostCrawlsOldLineStillValid(t *testing.T) {
	h, fa, _ := setupAgents(t)
	body := `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":200}` + "\n" + `{"ts":1795149300000,"ua":"Chrome","path":"/","status":200}`
	w := postCrawl(h, crawlTok, "", body)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `{"accepted":2,"kept":1}`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(fa.relays) != 0 {
		t.Errorf("unsigned lines relayed: %v", fa.relays)
	}
}

// A signed crawler fetch (for example ChatGPT-User) stays a crawler hit.
func TestPostCrawlsSignedCrawlerIsKept(t *testing.T) {
	h, fa, _ := setupAgents(t)
	line := `{"ts":1795149300000,"ua":"Mozilla/5.0 (compatible; ChatGPT-User/1.0)","path":"/a","status":200,"host":"example.com","sa":"\"https://chatgpt.com\"","si":"x","sig":"y"}`
	w := postCrawl(h, crawlTok, "", line)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"kept":1`) || len(fa.relays) != 0 {
		t.Errorf("%d %s relays %v", w.Code, w.Body, fa.relays)
	}
}

func TestPostCrawlsCapsRelays(t *testing.T) {
	h, fa, _ := setupAgents(t)
	var b strings.Builder
	for i := range maxRelaysPerRequest + 50 {
		fmt.Fprintf(&b, `{"ts":1795149300000,"ua":"Chrome","path":"/","status":0,"ip":"203.0.113.%d","host":"example.com","sa":"\"https://chatgpt.com\"","si":"x","sig":"y"}`+"\n", i%250)
	}
	if w := postCrawl(h, crawlTok, "", b.String()); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(fa.relays) != maxRelaysPerRequest {
		t.Errorf("%d relays, want %d", len(fa.relays), maxRelaysPerRequest)
	}
}

// The relay gets the page's method and path, so a signature that covers them can be checked.
func TestPostCrawlsRelaysMethodAndPath(t *testing.T) {
	h, fa, _ := setupAgents(t)
	line := `{"ts":1795149300000,"ua":"Mozilla/5.0 Chrome/131","path":"/docs/a","status":0,"ip":"203.0.113.9","host":"example.com","sa":"\"https://chatgpt.com\"","si":"s","sig":"g"`
	for _, body := range []string{line + `,"method":"GET"}`, line + `}`} {
		if w := postCrawl(h, crawlTok, "", body); w.Code != http.StatusAccepted {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if len(fa.signed) != 2 || fa.signed[0].Method != "GET" || fa.signed[0].Path != "/docs/a" || fa.signed[1].Method != "" {
		t.Errorf("relayed %+v", fa.signed)
	}
}

// Proxies write one address in many ways. The relay and the crawler check get the form beacons are matched by.
func TestPostCrawlsCleansTheAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"203.0.113.3": "203.0.113.3", "::ffff:203.0.113.3": "203.0.113.3", "203.0.113.3:51000": "203.0.113.3",
		" 203.0.113.3 ": "203.0.113.3", "[2001:db8::5]:443": "2001:db8::5", "[2001:db8::5]": "2001:db8::5",
		"2001:0DB8:0:0:0:0:0:5": "2001:db8::5", "fe80::1%eth0": "fe80::1", "unknown": "", "made-up-1-2": "", "": "",
	} {
		h, fa, _ := setupAgents(t)
		line := fmt.Sprintf(`{"ts":1795149300000,"ua":"Chrome","path":"/","status":0,"ip":%q,"host":"example.com","sa":"\"https://chatgpt.com\"","si":"s","sig":"g"}`, raw)
		if w := postCrawl(h, crawlTok, "", line); w.Code != http.StatusAccepted {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if len(fa.relays) != 1 || !strings.HasPrefix(fa.relays[0], "s|"+want+"|") {
			t.Errorf("%q relayed as %q, want %q", raw, fa.relays, want)
		}
	}
	h, _, db := setupAgents(t)
	if w := postCrawl(h, crawlTok, "", `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":200,"ip":"192.0.2.1:51000"}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var verified int
	if err := db.QueryRow(`SELECT verified FROM crawl_hits`).Scan(&verified); err != nil || verified != 1 {
		t.Errorf("a listed GPTBot address with a port: verified %d %v", verified, err)
	}
}

// While something else holds the write lock, a save cannot happen. The crawler hook sends its lines again after a
// 503, but drops them after a 500.
func TestBusyDatabaseIs503(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(50)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg, err := sites.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	h := New(db, reg, time.UTC)
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES('x', '1')`); err != nil {
		t.Fatal(err)
	}
	line := `{"ts":1795149300000,"ua":"GPTBot/1.2","path":"/a","status":200}`
	w := postCrawl(h, auth.Token{ID: "t", Name: "edge", Scope: "crawl", Site: "s"}, "", line)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Errorf("crawls: %d %s", w.Code, w.Body)
	}
	if w := send(h, http.MethodPost, "/api/goals", `{"site":"s","name":"g","kind":"page","match":"/"}`); w.Code != http.StatusServiceUnavailable {
		t.Errorf("goal: %d %s", w.Code, w.Body)
	}
}
