package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"trail/internal/agents"
	"trail/internal/auth"
	"trail/internal/demo"
	"trail/internal/edgegeo"
	"trail/internal/enrich"
	"trail/internal/meta"
	"trail/internal/sites"
	"trail/internal/store"
)

func spaGet(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestSPAFallback(t *testing.T) {
	h := spaHandler(fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("js()")},
	})
	if w := spaGet(h, "/assets/app.js"); w.Body.String() != "js()" {
		t.Errorf("asset: %d %q", w.Code, w.Body)
	}
	for _, p := range []string{"/assets/missing.js", "/assets/index-old.css"} {
		w := spaGet(h, p)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "app") || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %q %v, want an uncached 404", p, w.Code, w.Body, w.Header())
		}
	}
	for _, p := range []string{"/", "/visitors/u1", "/assets", "/../etc/passwd"} {
		if w := spaGet(h, p); w.Code != 200 || !strings.Contains(w.Body.String(), "app") {
			t.Errorf("%s: %d %q", p, w.Code, w.Body)
		}
	}
}

func TestSPANotBuilt(t *testing.T) {
	w := spaGet(spaHandler(fstest.MapFS{}), "/")
	if !strings.Contains(w.Body.String(), "dashboard not built") {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
}

func TestParseSites(t *testing.T) {
	got, err := parseSites(" a=Example.com, b=b.dev ,")
	if err != nil || len(got) != 2 || got["a"] != "example.com" || got["b"] != "b.dev" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := parseSites("nodomain"); err == nil {
		t.Fatal("want error")
	}
}

const (
	testRead  = "read-token-aaaaaaaaaaaaaaaaaaaa"
	testWrite = "write-token-bbbbbbbbbbbbbbbbbbbb"
)

func testRoutes(t *testing.T) http.Handler { return testRoutesDemo(t, nil) }

func testRoutesDemo(t *testing.T, demoH http.Handler) http.Handler {
	t.Helper()
	h, _ := testRoutesWith(t, demoH, nil)
	return h
}

// testRoutesWith builds the routes over a fresh store with site s
// (example.com), and the given demo handler and agent directory.
func testRoutesWith(t *testing.T, demoH http.Handler, dir agentDirectory) (http.Handler, *store.Store) {
	t.Helper()
	return testRoutesOn(t, filepath.Join(t.TempDir(), "r.db"), demoH, dir)
}

// testRoutesAt is testRoutesWith on the database file at path.
func testRoutesAt(t *testing.T, path string) (http.Handler, *store.Store) {
	t.Helper()
	return testRoutesOn(t, path, nil, nil)
}

func testRoutesOn(t *testing.T, path string, demoH http.Handler, dir agentDirectory) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.Enqueue(store.Event{SiteID: "s", Type: "pageview", AnonID: "A", SessionID: "x", Path: "/", TS: time.Now().UnixMilli() - 1000, Env: "production"})
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	geo, _ := enrich.OpenGeo("")
	toks, err := auth.ParseTokens("ci:" + testRead + ":read,admin:" + testWrite + ":write")
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New("pw", []byte("0123456789abcdef0123456789abcdef"))
	a.SetTokens(toks)
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addEnvSites(reg, map[string]string{"s": "example.com"}, t.Logf); err != nil {
		t.Fatal(err)
	}
	return routes(st, geo, reg, time.UTC, a, fstest.MapFS{"index.html": {Data: []byte("app")}}, demoH, 0, nil, dir, appConfig{Version: "test", TZ: "UTC"}), st
}

func TestAddEnvSitesKeepsEdits(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg, _ := sites.Open(st.DB())
	if _, err := addEnvSites(reg, map[string]string{"a": "a.com"}, t.Logf); err != nil {
		t.Fatal(err)
	}
	edited := "edited.com"
	if _, err := reg.Update("a", &edited, nil); err != nil {
		t.Fatal(err)
	}
	// A restart with the same TRAIL_SITES must not undo the dashboard edit.
	if _, err := addEnvSites(reg, map[string]string{"a": "a.com", "b": "b.com"}, t.Logf); err != nil {
		t.Fatal(err)
	}
	if s, _ := reg.Get("a"); s.Domain != "edited.com" {
		t.Errorf("env overwrote edit: %+v", s)
	}
	if _, ok := reg.Get("b"); !ok {
		t.Error("new env site not added")
	}
	if _, err := addEnvSites(reg, map[string]string{"c": "https://c.com"}, t.Logf); err == nil {
		t.Error("invalid env domain: want error")
	}
}

// An entry that v0.2.0 accepted and the rules for new sites refuse must not stop the server, which would
// take every other site down: on an empty database, and when the site was deleted in the dashboard.
func TestAddEnvSitesLeavesOutRefusedEntries(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var logged strings.Builder
	logf := func(format string, args ...any) { fmt.Fprintf(&logged, format+"\n", args...) }
	env := map[string]string{"intra": "intranet", "all": "all.com", "a": "a.com", "b": "b.com"}
	start := func() *sites.Registry {
		t.Helper()
		logged.Reset()
		reg, err := sites.Open(st.DB())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := addEnvSites(reg, env, logf); err != nil {
			t.Fatalf("the server does not start: %v", err)
		}
		for id, want := range map[string]bool{"a": true, "b": true, "all": false} {
			if _, ok := reg.Get(id); ok != want {
				t.Errorf("site %s registered: %v, want %v", id, ok, want)
			}
		}
		return reg
	}
	refused := "TRAIL_SITES intra=intranet is left out, the other sites are not affected: invalid site: domain needs a dot"
	reg := start()
	if _, ok := reg.Get("intra"); ok || !strings.Contains(logged.String(), refused) || !strings.Contains(logged.String(), "TRAIL_SITES all=all.com is left out") {
		t.Errorf("intra registered: %v, log:\n%s", ok, &logged)
	}
	// A database of v0.2.0 holds the site: it is kept without a word until somebody deletes it.
	if _, err := st.DB().Exec(`INSERT INTO sites(id, domain, origins, created) VALUES('intra', 'intranet', '', 1)`); err != nil {
		t.Fatal(err)
	}
	if reg = start(); strings.Contains(logged.String(), "intra") {
		t.Errorf("a site that exists is logged: %s", &logged)
	}
	if err := reg.Remove("intra", false); err != nil {
		t.Fatal(err)
	}
	if start(); !strings.Contains(logged.String(), refused) {
		t.Errorf("after the delete, log:\n%s", &logged)
	}
}

func TestV1SitesNeedWriteScope(t *testing.T) {
	h := testRoutes(t)
	body := `{"id":"blog","domain":"blog.dev"}`
	if w := do(h, "POST", "/api/v1/sites", testRead, body); w.Code != http.StatusForbidden {
		t.Fatalf("read POST: %d", w.Code)
	}
	if w := do(h, "POST", "/api/v1/sites", testWrite, body); w.Code != http.StatusCreated {
		t.Fatalf("write POST: %d %s", w.Code, w.Body)
	}
	if w := do(h, "PATCH", "/api/v1/sites/blog", testRead, `{"origins":[]}`); w.Code != http.StatusForbidden {
		t.Fatalf("read PATCH: %d", w.Code)
	}
	if w := do(h, "GET", "/api/v1/sites/blog/status", testRead, ""); w.Code != 200 {
		t.Fatalf("read status: %d %s", w.Code, w.Body)
	}
	if w := do(h, "DELETE", "/api/v1/sites/blog", testWrite, ""); w.Code != http.StatusNoContent {
		t.Fatalf("write DELETE: %d", w.Code)
	}
}

func TestIngestRouteChecksOrigin(t *testing.T) {
	h := testRoutes(t)
	ev := `{"s":"s","t":"pageview","a":"a1","u":"https://example.com/"}`
	for origin, want := range map[string]int{"https://example.com": 204, "https://evil.com": 403, "": 403} {
		r := httptest.NewRequest("POST", "/_t/e", strings.NewReader(ev))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("origin %q: %d, want %d", origin, w.Code, want)
		}
	}
}

func do(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestV1ReadAPI(t *testing.T) {
	h := testRoutes(t)
	if w := do(h, "GET", "/api/v1/stats?site=s", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	for _, path := range []string{"/api/v1/sites", "/api/v1/stats?site=s", "/api/v1/goals/report?site=s", "/api/v1/goals?site=s"} {
		if w := do(h, "GET", path, testRead, ""); w.Code != 200 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	w := do(h, "GET", "/api/v1/stats?site=s", testRead, "")
	if !strings.Contains(w.Body.String(), `"visitors":1`) {
		t.Errorf("stats body %s", w.Body)
	}
	// Bearer tokens don't open the cookie API.
	if w := do(h, "GET", "/api/stats?site=s", testWrite, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("cookie route with token: %d", w.Code)
	}
}

func TestSiteAllRefusedForTokens(t *testing.T) {
	h := testRoutes(t)
	for _, path := range []string{"/api/v1/stats?site=all", "/api/v1/series?site=all&metric=visitors", "/api/v1/breakdown?site=all&dim=path"} {
		w := do(h, "GET", path, testRead, "")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "pick a site") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := do(h, "GET", "/api/v1/sites/summary?site=all", testRead, ""); w.Code != 200 {
		t.Errorf("sites/summary site=all: %d %s", w.Code, w.Body)
	}
}

func TestV1ReadTokenCannotWrite(t *testing.T) {
	h := testRoutes(t)
	goal := `{"site":"s","name":"Home","kind":"page","match":"/"}`
	if w := do(h, "POST", "/api/v1/goals", testRead, goal); w.Code != http.StatusForbidden {
		t.Fatalf("read POST: %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/v1/goals/1?site=s", testRead, ""); w.Code != http.StatusForbidden {
		t.Fatalf("read DELETE: %d", w.Code)
	}
	w := do(h, "POST", "/api/v1/goals", testWrite, goal)
	if w.Code != http.StatusCreated {
		t.Fatalf("write POST: %d %s", w.Code, w.Body)
	}
	if w := do(h, "DELETE", "/api/v1/goals/1?site=s", testWrite, ""); w.Code != http.StatusNoContent {
		t.Fatalf("write DELETE: %d %s", w.Code, w.Body)
	}
}

func TestV1TokenCannotLogin(t *testing.T) {
	h := testRoutes(t)
	for _, path := range []string{"/api/v1/login", "/api/login"} {
		w := do(h, "POST", path, testWrite, `{"password":""}`)
		if w.Code < 400 || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: %d cookie %q", path, w.Code, w.Header().Get("Set-Cookie"))
		}
	}
}

// A browser that logs out has no session left; a request without one (another website, SameSite=Strict) changes nothing.
func TestLogoutEndsTheSession(t *testing.T) {
	srv := httptest.NewServer(testRoutes(t))
	defer srv.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar}
	do := func(c *http.Client, method, path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res
	}
	if res := do(http.DefaultClient, "POST", "/api/logout", ""); res.StatusCode != 401 || len(res.Cookies()) != 0 {
		t.Fatalf("logout without a session: %d, cookies %v", res.StatusCode, res.Cookies())
	}
	if res := do(c, "POST", "/api/login", `{"password":"pw"}`); res.StatusCode != 204 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	if res := do(c, "GET", "/api/sites", ""); res.StatusCode != 200 {
		t.Fatalf("sites while logged in: %d", res.StatusCode)
	}
	if res := do(c, "GET", "/api/logout", ""); res.StatusCode == 204 {
		t.Fatal("GET /api/logout signs out")
	}
	if res := do(c, "POST", "/api/logout", ""); res.StatusCode != 204 {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	if res := do(c, "GET", "/api/sites", ""); res.StatusCode != 401 {
		t.Fatalf("sites after logout: %d, want 401", res.StatusCode)
	}
}

func TestMCPRoute(t *testing.T) {
	h := testRoutes(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_stats","arguments":{"site":"s","range":"24h"}}}`
	if w := do(h, "POST", "/mcp", "", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := do(h, "POST", "/mcp", testRead+"x", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: %d", w.Code)
	}
	w := do(h, "POST", "/mcp", testRead, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `\"visitors\":1`) {
		t.Fatalf("read token: %d %s", w.Code, w.Body)
	}
}

// A mistyped MCP URL never answers with the dashboard page (#288): a client read its HTML as a
// broken JSON-RPC reply. A trailing slash is the same endpoint, and the dashboard is only for GET
// and HEAD.
func TestMCPRouteMistyped(t *testing.T) {
	h := testRoutes(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if w := do(h, "POST", "/mcp/", "", body); w.Code != http.StatusUnauthorized {
		t.Errorf("/mcp/ without a token: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/mcp/", testRead, body); w.Code != 200 || !strings.Contains(w.Body.String(), "get_stats") {
		t.Errorf("/mcp/: %d %s", w.Code, w.Body)
	}
	for _, m := range []string{"GET", "POST"} {
		if w := do(h, m, "/mcp/x", testRead, body); w.Code != http.StatusNotFound {
			t.Errorf("%s /mcp/x: %d %s", m, w.Code, w.Body)
		}
	}
	for _, p := range []string{"/MCP", "/", "/visitors"} {
		w := do(h, "POST", p, "", body)
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" || strings.Contains(w.Body.String(), "app") {
			t.Errorf("POST %s: %d %s", p, w.Code, w.Body)
		}
	}
	for _, m := range []string{"GET", "HEAD"} {
		if w := do(h, m, "/visitors", "", ""); w.Code != 200 {
			t.Errorf("%s /visitors: %d", m, w.Code)
		}
	}
}

func TestTrackerRoutes(t *testing.T) {
	h := testRoutes(t)
	for _, p := range []string{"/_t/t.js", "/_t/t.p.js"} {
		if w := do(h, "GET", p, "", ""); w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := do(h, "GET", "/_t/nope.js", "", ""); w.Code != 404 {
		t.Errorf("unknown tracker file: %d", w.Code)
	}
}

func TestParseSecret(t *testing.T) {
	a, err1 := parseSecret("")
	b, err2 := parseSecret("")
	if err1 != nil || err2 != nil || len(a) != 32 || string(a) == string(b) {
		t.Fatal("unset secret must be random 32 bytes")
	}
	s := strings.Repeat("k", 32)
	if got, err := parseSecret(s); err != nil || string(got) != s {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := parseSecret("short"); err == nil {
		t.Fatal("short secret: want error")
	}
}

func TestSecretKeepsLogin(t *testing.T) {
	secret, _ := parseSecret(strings.Repeat("k", 32))
	login := func(a *auth.Auth) *http.Cookie {
		w := httptest.NewRecorder()
		a.Login(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"password":"pw"}`)))
		return w.Result().Cookies()[0]
	}
	c := login(auth.New("pw", secret))
	// A new process with the same TRAIL_SECRET accepts the old cookie.
	r := httptest.NewRequest("GET", "/api/x", nil)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	auth.New("pw", secret).Require(http.NotFoundHandler()).ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cookie rejected after restart: %d", w.Code)
	}
}

func TestDemoRoutes(t *testing.T) {
	d, err := demo.New(time.UTC, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	h := testRoutesDemo(t, d)
	w := do(h, "GET", "/api/demo/stats?site=demo", "", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `"visitors":0`) {
		t.Fatalf("demo stats: %d %s", w.Code, w.Body)
	}
	for _, m := range []string{"POST", "DELETE", "PUT", "PATCH"} {
		if w := do(h, m, "/api/demo/goals", "", `{"site":"demo","name":"x","kind":"page","match":"/"}`); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", m, w.Code)
		}
	}
	// Isolation: the demo cannot see the real site "s", even with a token.
	for _, tok := range []string{"", testWrite} {
		if w := do(h, "GET", "/api/demo/stats?site=s", tok, ""); w.Code == 200 {
			t.Errorf("demo served real site (token %q): %s", tok, w.Body)
		}
	}
	if w := do(h, "GET", "/api/demo/sites", "", ""); strings.Contains(w.Body.String(), "example.com") {
		t.Errorf("demo lists real sites: %s", w.Body)
	}
	// The real API stays locked.
	if w := do(h, "GET", "/api/stats?site=demo", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("real API without cookie: %d", w.Code)
	}
}

// One visitor cannot keep the demo, which has one connection, busy for everybody (#74).
func TestDemoLimitsEachVisitor(t *testing.T) {
	h := testRoutesDemo(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ask := func(ip string) int {
		r := httptest.NewRequest(http.MethodGet, "/api/demo/stats", nil)
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	refused := 0
	for range 400 {
		if ask("203.0.113.7") == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused < 200 {
		t.Errorf("%d of 400 requests at once were refused", refused)
	}
	if code := ask("203.0.113.8"); code != http.StatusOK {
		t.Errorf("another visitor: %d", code)
	}
}

func TestDemoOffByDefault(t *testing.T) {
	if w := do(testRoutes(t), "GET", "/api/demo/stats?site=demo", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("demo mounted when off: %d", w.Code)
	}
}

func TestParseRPS(t *testing.T) {
	for in, want := range map[string]float64{"": 50, "10": 10, "0": 0, "2.5": 2.5} {
		if got, err := parseRPS(in); err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"-1", "fast", "NaN"} {
		if _, err := parseRPS(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

// With no TRAIL_GEO_DB, /api/config reports the embedded country database.
func TestConfigReportsGeo(t *testing.T) {
	h := testRoutes(t)
	lw := httptest.NewRecorder()
	h.ServeHTTP(lw, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"password":"pw"}`)))
	if lw.Code != http.StatusOK && lw.Code != http.StatusNoContent {
		t.Fatalf("login: %d", lw.Code)
	}
	r := httptest.NewRequest("GET", "/api/config", nil)
	for _, c := range lw.Result().Cookies() {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var cfg struct {
		Geo enrich.GeoInfo `json:"geo"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("config %d %s: %v", w.Code, w.Body, err)
	}
	if cfg.Geo.Source != enrich.SourceEmbedded || len(cfg.Geo.Build) != len("2006-01") {
		t.Errorf("geo = %+v", cfg.Geo)
	}
}

// claudeAgentUA is a Claude agent browser's user agent (research note).
const claudeAgentUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Claude-Agent/1.0"

func storedRow(t *testing.T, st *store.Store, cols string) string {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := st.DB().QueryRow(`SELECT ` + cols + ` FROM events WHERE anon_id='b1'`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

const wireEvent = `{"s":"s","t":"pageview","a":"b1","u":"https://example.com/"}`

func TestRoutesWireAgents(t *testing.T) {
	h, st := testRoutesWith(t, nil, agents.NewDirectory(agents.DirOptions{Disabled: true}))
	r := httptest.NewRequest("POST", "/_t/e", strings.NewReader(wireEvent))
	r.Header.Set("Origin", "https://example.com")
	r.Header.Set("User-Agent", claudeAgentUA)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	if got := storedRow(t, st, `agent || '|' || agent_via || '|' || is_bot`); got != "claude-agent|ua|1" {
		t.Fatalf("stored %q", got)
	}
}

func TestRoutesWireProxy(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	tok, err := meta.CreateToken(st.DB(), "proxy", meta.ScopeCrawl, "s")
	if err != nil {
		t.Fatal(err)
	}
	ip, geo, src, host := "203.0.113.9", "IN|MH|Mumbai", "vercel", "example.com"
	r := httptest.NewRequest("POST", "/_t/e", strings.NewReader(wireEvent))
	r.RemoteAddr = "76.76.21.21:443" // a platform edge, not a trusted proxy
	r.Header.Set("Origin", "https://example.com")
	r.Header.Set("X-Trail-IP", ip)
	r.Header.Set("X-Trail-Geo", geo)
	r.Header.Set("X-Trail-Geo-Src", src)
	r.Header.Set("X-Trail-Host", host)
	r.Header.Set("X-Trail-Proxy", edgegeo.SignProxy(tok.Token, "s", time.Now().Unix(), ip, geo, src, host, []byte(wireEvent)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	if got := storedRow(t, st, `country || '|' || region || '|' || city || '|' || geo_src`); got != "IN|Maharashtra|Mumbai|vercel" {
		t.Fatalf("stored %q", got)
	}
}

func TestRoutesCFGeoNotFromLoopback(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	r := httptest.NewRequest("POST", "/_t/e", strings.NewReader(wireEvent))
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("Origin", "https://example.com")
	r.Header.Set("X-Forwarded-For", "8.8.8.8")
	r.Header.Set("CF-IPCountry", "DE")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := storedRow(t, st, `country || '|' || geo_src`); got != "US|" {
		t.Fatalf("stored %q, want the database country for 8.8.8.8", got)
	}
}

func TestAgentListsEnv(t *testing.T) {
	for v, off := range map[string]bool{"": false, "off": true} {
		got, err := parseAgentLists(v)
		if err != nil || got != off {
			t.Errorf("%q: off=%v err=%v, want off=%v", v, got, err, off)
		}
	}
	for _, v := range []string{"on", "OFF", "0", "false", " off"} {
		if _, err := parseAgentLists(v); err == nil || !strings.Contains(err.Error(), "TRAIL_AGENT_LISTS") {
			t.Errorf("%q: err %v, want one naming TRAIL_AGENT_LISTS", v, err)
		}
	}
}

func TestLoginUsesForwardedClient(t *testing.T) {
	h := testRoutes(t)
	for i := range 6 {
		r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"nope"}`))
		r.RemoteAddr = "10.0.0.2:5555" // a private proxy, trusted by default
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i%5+1))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("login %d: %d, want 401 (keyed by the forwarded client, not the proxy)", i+1, w.Code)
		}
	}
}

// A stranger's failed logins on Fly.io must count against the stranger. The last
// X-Forwarded-For entry there is the app's own address, the same for everyone.
func TestLoginOnFlyCountsTheVisitor(t *testing.T) {
	t.Setenv("TRAIL_TRUSTED_PROXIES", "")
	t.Setenv("FLY_APP_NAME", "my-trail")
	ips, err := trustedProxies()
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New("pw", []byte("0123456789abcdef0123456789abcdef"))
	a.SetClientIP(ips.ClientIP)
	login := func(ip, pw string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"`+pw+`"}`))
		r.RemoteAddr = "172.16.3.2:5555"
		r.Header.Set("X-Forwarded-For", ip+", 66.241.124.9")
		r.Header.Set("Fly-Client-IP", ip)
		w := httptest.NewRecorder()
		a.Login(w, r)
		return w.Code
	}
	for range 5 {
		login("203.0.113.66", "nope")
	}
	if c := login("203.0.113.66", "nope"); c != http.StatusTooManyRequests {
		t.Fatalf("stranger: %d, want 429", c)
	}
	if c := login("198.51.100.7", "pw"); c != http.StatusNoContent {
		t.Fatalf("owner: %d, want 204", c)
	}
}

func TestServerTZDefault(t *testing.T) {
	t.Setenv("TRAIL_TZ", "")
	if loc, err := serverTZ(); err != nil || loc.String() != "UTC" {
		t.Fatalf("default: %v %v", loc, err)
	}
	t.Setenv("TRAIL_TZ", "Europe/Berlin")
	if loc, err := serverTZ(); err != nil || loc.String() != "Europe/Berlin" {
		t.Fatalf("berlin: %v %v", loc, err)
	}
	t.Setenv("TRAIL_TZ", "Nope/Zone")
	if _, err := serverTZ(); err == nil || !strings.Contains(err.Error(), "TRAIL_TZ") {
		t.Fatalf("bad zone: %v", err)
	}
}

func TestCompactAndUnfoldSubcommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.EnqueueBatch([]store.Event{
		{SiteID: "s", Type: "pageview", AnonID: "a", SessionID: "x", Path: "/", TS: 1000},
		{SiteID: "s", Type: "engage", AnonID: "a", SessionID: "x", Path: "/", TS: 6000, EngagedMs: 4000},
	})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runUnfold(path, &out); err != nil || !strings.Contains(out.String(), "Unfolded 1 engage rows") {
		t.Fatalf("unfold: %v %q", err, out.String())
	}
	release, _ := store.Serve(path)
	if err := runUnfold(path, &out); err == nil || !strings.Contains(err.Error(), "stop it") {
		t.Errorf("unfold under a running server: %v", err)
	}
	release()
	out.Reset()
	if err := runCompact(path, &out); err != nil || !strings.Contains(out.String(), "Compacted") {
		t.Fatalf("compact: %v %q", err, out.String())
	}
	if err := runUnfold(filepath.Join(t.TempDir(), "none.db"), &out); err == nil {
		t.Error("unfold of a missing database succeeded")
	}
}

// Defence in depth for a dashboard that shows text strangers sent (#71).
func TestSecurityHeaders(t *testing.T) {
	h := testRoutes(t)
	for _, p := range []string{"/", "/share/shr_x", "/_t/t.js", "/api/sites", "/api/share/shr_x/meta", "/healthz"} {
		w := spaGet(h, p)
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", p)
		}
		if page := p == "/" || p == "/share/shr_x"; page != strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'self'") {
			t.Errorf("%s: policy %q", p, w.Header().Get("Content-Security-Policy"))
		}
	}
}

// A command that takes no arguments must not run when it gets some: reset-password --help reset the password.
func TestCommandLine(t *testing.T) {
	for _, c := range []struct {
		args string
		cmd  string
		help bool
		bad  bool
	}{
		{"", "serve", false, false},
		{"--help", "--help", true, false},
		{"reset-password", "reset-password", false, false},
		{"reset-password --help", "reset-password", true, false},
		{"serve --addr :9999", "serve", false, true},
		{"compact now", "compact", false, true},
		{"seed --help", "seed", false, false},
		{"crawlers import --site a -", "crawlers", false, false},
	} {
		cmd, _, help, err := command(strings.Fields(c.args))
		if cmd != c.cmd || help != c.help || (err != nil) != c.bad {
			t.Errorf("trail %s: command %s, help %v, error %v", c.args, cmd, help, err)
		}
	}
}
