package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trail/internal/meta"
	"trail/internal/query"
	"trail/internal/share"
	"trail/internal/sites"
	"trail/internal/store"
)

// shareFixture serves site s with two people: alice (identified, IN, bought
// something) and anon B (US), plus site o.
type shareFixture struct {
	db    *sql.DB
	h     http.Handler
	clock *time.Time
}

func newShareFixture(t *testing.T) *shareFixture { return newShareFixtureWith(t) }

// newShareFixtureWith is newShareFixture plus extra events (SiteID s unless set).
func newShareFixtureWith(t *testing.T, extra ...store.Event) *shareFixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now()
	ts := now.Add(-time.Hour).UnixMilli()
	for _, e := range []store.Event{
		{SiteID: "s", Type: "pageview", AnonID: "anonA", SessionID: "sa", Path: "/", Country: "IN", TS: ts, Env: "production"},
		{SiteID: "s", Type: "identify", AnonID: "anonA", SessionID: "sa", UserID: "alice@example.com", TS: ts + 1, Env: "production"},
		{SiteID: "s", Type: "event", Name: "Purchase", Props: `{"amount":49,"currency":"USD"}`, AnonID: "anonA", SessionID: "sa", Path: "/", Country: "IN", TS: ts + 2, Env: "production"},
		{SiteID: "s", Type: "pageview", AnonID: "anonB", SessionID: "sb", Path: "/pricing", Country: "US", TS: ts + 3, Env: "production"},
		{SiteID: "o", Type: "pageview", AnonID: "anonO", SessionID: "so", Path: "/other", Country: "US", TS: ts, Env: "production"},
	} {
		st.Enqueue(e)
	}
	for _, e := range extra {
		if e.SiteID == "" {
			e.SiteID = "s"
		}
		if e.Env == "" {
			e.Env = "production"
		}
		if e.TS == 0 {
			e.TS = ts + 10
		}
		st.Enqueue(e)
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	reg, _ := sites.Open(st.DB())
	for id, d := range map[string]string{"s": "example.com", "o": "other.com"} {
		if _, err := reg.Add(sites.Site{ID: id, Domain: d, Origins: []string{"staging.internal.test"}}); err != nil {
			t.Fatal(err)
		}
	}
	f := &shareFixture{db: st.DB(), clock: &now}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	f.h = ShareHandler(st.DB(), reg, ist, WithClock(func() time.Time { return *f.clock }))
	return f
}

func (f *shareFixture) share(t *testing.T, state string, hideRevenue bool, ttl time.Duration) (meta.Share, string) {
	t.Helper()
	sh, plain, err := meta.CreateShare(f.db, "s", "test", state, hideRevenue, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return sh, plain
}

func (f *shareFixture) get(token, route string) *httptest.ResponseRecorder {
	return get(f.h, "/api/share/"+token+"/"+route)
}

func TestShareExpiredIs410(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 24*time.Hour)
	if w := f.get(tok, "stats?range=7d"); w.Code != 200 {
		t.Fatalf("fresh: %d %s", w.Code, w.Body)
	}
	*f.clock = f.clock.Add(25 * time.Hour)
	w := f.get(tok, "stats?range=7d")
	if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "expired or was revoked") {
		t.Fatalf("expired: %d %s", w.Code, w.Body)
	}
	if w := f.get(tok, "meta"); w.Code != http.StatusGone {
		t.Fatalf("expired meta: %d", w.Code)
	}
}

func TestShareRevokedIs410(t *testing.T) {
	f := newShareFixture(t)
	sh, tok := f.share(t, "", false, 0)
	if err := meta.RevokeShare(f.db, sh.ID); err != nil {
		t.Fatal(err)
	}
	if w := f.get(tok, "stats"); w.Code != http.StatusGone {
		t.Fatalf("revoked: %d", w.Code)
	}
	if w := f.get("shr_"+strings.Repeat("A", 43), "stats"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", w.Code)
	}
}

func TestShareForcesSiteAndFilters(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "range=7d&f=country:IN", false, 0)
	w := f.get(tok, "breakdown?dim=path&range=7d&site=o&f=country:US")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if body := w.Body.String(); !strings.Contains(body, `"key":"/"`) || strings.Contains(body, "/pricing") || strings.Contains(body, "/other") {
		t.Fatalf("filters not forced: %s", body)
	}
	var m meta.ShareMeta
	w = f.get(tok, "meta")
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || m.Site.ID != "s" || m.State != "range=7d&f=country:IN" {
		t.Fatalf("meta: %s", w.Body)
	}
}

// A search on the server could test whether somebody was here, so a share link's is ignored.
func TestShareIgnoresSearch(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 0)
	for _, q := range []string{"visitors", "visitors?search=alice", "visitors?search=nobody", "sessions?search=nobody"} {
		if w := f.get(tok, q); w.Code != 200 || w.Header().Get("X-Total-Count") != "2" {
			t.Errorf("%s: %d, %s rows, want 2", q, w.Code, w.Header().Get("X-Total-Count"))
		}
	}
}

func TestSharePseudonymStableAndUnlinkable(t *testing.T) {
	f := newShareFixture(t)
	_, tok1 := f.share(t, "", false, 0)
	_, tok2 := f.share(t, "", false, 0)
	// Neither ids nor settings; "sa" and "sb" are the session ids (#379, #380).
	raw := []string{"anonA", "anonB", "alice@example.com", `"sa"`, `"sb"`, "staging.internal.test"}
	label := func(tok string) string {
		w := f.get(tok, "visitors?range=7d")
		var rows []map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != 2 {
			t.Fatalf("visitors: %d %s", w.Code, w.Body)
		}
		return rows[0]["label"].(string) + "|" + rows[0]["person"].(string)
	}
	a1, a1again, a2 := label(tok1), label(tok1), label(tok2)
	if a1 != a1again || a1 == a2 || !strings.HasPrefix(a1, "Visitor ") {
		t.Fatalf("labels %q %q %q", a1, a1again, a2)
	}
	routes := []string{"stats", "series?metric=visitors", "breakdown?dim=path", "visitors", "sessions", "live", "changes",
		"heatmap", "acquisition", "campaigns", "ai-referrals", "events", "goals", "goals/report", "funnels", "revenue", "crawlers", "notes", "meta", "sites"}
	for _, r := range routes {
		sep := "?"
		if strings.Contains(r, "?") {
			sep = "&"
		}
		w := f.get(tok1, r+sep+"range=7d")
		for _, id := range raw {
			if strings.Contains(w.Body.String(), id) {
				t.Errorf("%s leaks %q: %s", r, id, w.Body)
			}
		}
	}
}

func TestShareJourneyAcceptsOpaqueId(t *testing.T) {
	f := newShareFixture(t)
	sh, tok := f.share(t, "", false, 0)
	_, key, err := meta.LookupShare(f.db, tok, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_ = sh
	opaque, _ := share.Pseudonym(key, "alice@example.com")
	w := f.get(tok, "journey?person="+opaque)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"steps"`) {
		t.Fatalf("journey: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "alice@example.com") {
		t.Fatalf("journey leaks the user id: %s", w.Body)
	}
	if w := f.get(tok, "journey?person=alice@example.com"); w.Code != http.StatusNotFound {
		t.Errorf("raw id accepted: %d", w.Code)
	}
	_, tok2 := f.share(t, "", false, 0)
	if w := f.get(tok2, "journey?person="+opaque); w.Code != http.StatusNotFound {
		t.Errorf("another link's id accepted: %d", w.Code)
	}
}

// The AI visibility screen reads three reports of its own; a link that opens there needs them all (#171).
func TestShareAIReports(t *testing.T) {
	f := newShareFixtureWith(t, store.Event{Type: "pageview", AnonID: "anonAgent", SessionID: "sg", Path: "/docs", Agent: "claude-agent", AgentVia: "ua"})
	_, tok := f.share(t, "range=7d", true, 0)
	for _, r := range []string{"ai-visibility", "ai-setup", "agents"} {
		w := f.get(tok, r+"?site=o")
		if w.Code != 200 || strings.Contains(w.Body.String(), "anon") || strings.Contains(w.Body.String(), "/other") {
			t.Errorf("%s: %d %s", r, w.Code, w.Body)
		}
	}
	var a struct {
		Latest []struct{ Person, Entry string }
	}
	w := f.get(tok, "agents")
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || len(a.Latest) != 1 || a.Latest[0].Entry != "/docs" {
		t.Fatalf("agents: %v %s", err, w.Body)
	}
	if w := f.get(tok, "journey?person="+a.Latest[0].Person); w.Code != 200 || !strings.Contains(w.Body.String(), "/docs") {
		t.Errorf("journey of an agent: %d %s", w.Code, w.Body)
	}
}

func TestShareHideRevenue(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", true, 0)
	for _, r := range []string{"revenue", "revenue/breakdown?dim=source", "series?metric=revenue"} {
		if w := f.get(tok, r); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", r, w.Code)
		}
	}
	w := f.get(tok, "stats?range=7d")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"revenueMinor":0`) {
		t.Errorf("stats: %d %s", w.Code, w.Body)
	}
	w = f.get(tok, "meta")
	if !strings.Contains(w.Body.String(), `"revenue":false`) || !strings.Contains(w.Body.String(), `"hideRevenue":true`) {
		t.Errorf("meta: %s", w.Body)
	}
	_, open := f.share(t, "", false, 0)
	if w := f.get(open, "stats?range=7d"); !strings.Contains(w.Body.String(), `"revenueMinor":4900`) {
		t.Logf("revenue sum not in stats yet (B1/B3): %s", w.Body)
	}
}

func TestShareNoWrites(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 0)
	for _, m := range []string{http.MethodPost, http.MethodDelete, http.MethodPatch, http.MethodPut} {
		w := send(f.h, m, "/api/share/"+tok+"/goals", `{"site":"s","name":"x","kind":"page","match":"/"}`)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", m, w.Code)
		}
	}
	for _, r := range []string{"tokens", "shares", "views", "sites/s/export", "config", "../tokens"} {
		if w := f.get(tok, r); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", r, w.Code)
		}
	}
	if w := f.get(tok, "stats"); w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Error("no Referrer-Policy")
	}
}

func TestShareRateLimit429(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 0)
	for i := range shareRateLimit {
		if w := f.get(tok, "goals"); w.Code != 200 {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	if w := f.get(tok, "goals"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", w.Code)
	}
	_, other := f.share(t, "", false, 0)
	if w := f.get(other, "goals"); w.Code != 200 {
		t.Fatalf("another link shares the bucket: %d", w.Code)
	}
}

// One viewer over the limit does not shut out the others of the same link.
func TestShareRateLimitIsPerViewer(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", false, 0)
	from := func(ip string) int {
		r := httptest.NewRequest("GET", "/api/share/"+tok+"/goals", nil)
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		return w.Code
	}
	for range shareRateLimit {
		from("203.0.113.1")
	}
	if a, b := from("203.0.113.1"), from("203.0.113.2"); a != http.StatusTooManyRequests || b != 200 {
		t.Errorf("the busy viewer got %d, the other one %d", a, b)
	}
}

// Every tab of AI visibility works on a share link. Agents cannot be filtered, so a link with filters
// has no agents report: it would show more than the link was made for.
func TestShareAIVisibility(t *testing.T) {
	f := newShareFixtureWith(t, store.Event{Type: "pageview", AnonID: "agent1", SessionID: "sg", Path: "/secret", Agent: "claude", AgentVia: "ua"})
	_, all := f.share(t, "range=7d", false, 0)
	_, filtered := f.share(t, "range=7d&f=path:/", false, 0)
	for _, route := range []string{"ai-visibility", "agents", "ai-setup", "crawlers"} {
		w := f.get(all, route)
		if w.Code != 200 {
			t.Errorf("%s: %d %s", route, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "agent1") {
			t.Errorf("%s names the person: %s", route, w.Body)
		}
	}
	if w := f.get(filtered, "agents"); w.Code != http.StatusNotFound {
		t.Errorf("agents of a filtered link: %d %s", w.Code, w.Body)
	}
}

func TestShareHideRevenueStripsPurchaseProps(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "", true, 0)
	_, key, _ := meta.LookupShare(f.db, tok, time.Now())
	opaque, _ := share.Pseudonym(key, "alice@example.com")
	for _, route := range []string{"events?range=7d", "events/detail?range=7d&name=Purchase", "journey?person=" + opaque} {
		w := f.get(tok, route)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", route, w.Code, w.Body)
		}
		t.Log(route, w.Body.String())
		for _, leak := range []string{`"amount"`, `"currency"`, `"USD"`} {
			if strings.Contains(w.Body.String(), leak) {
				t.Errorf("%s leaks %s: %s", route, leak, w.Body)
			}
		}
	}
	_, open := f.share(t, "", false, 0)
	if w := f.get(open, "events/detail?range=7d&name=Purchase"); !strings.Contains(w.Body.String(), `"amount"`) {
		t.Errorf("open link lost props: %s", w.Body)
	}
}

func alice2() store.Event {
	return store.Event{Type: "pageview", AnonID: "anonA", SessionID: "sa2", Path: "/admin", Country: "US"}
}

func TestShareJourneyHonoursForcedFilter(t *testing.T) {
	f := newShareFixtureWith(t, alice2())
	_, tok := f.share(t, "f=country:IN", false, 0)
	_, key, _ := meta.LookupShare(f.db, tok, time.Now())
	opaque, _ := share.Pseudonym(key, "alice@example.com")
	w := f.get(tok, "journey?person="+opaque)
	if w.Code != 200 {
		t.Fatalf("journey: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"path":"/"`) || strings.Contains(w.Body.String(), "/admin") {
		t.Errorf("share journey ignores the forced filter: %s", w.Body)
	}
}

// The link's range is fixed: what a visitor did before it, or how often they came, is not shown (#369).
func TestShareJourneyKeepsToTheRange(t *testing.T) {
	old := time.Now().AddDate(0, 0, -20).UnixMilli()
	f := newShareFixtureWith(t,
		store.Event{Type: "pageview", AnonID: "anonB", SessionID: "sb0", Path: "/before", TS: old})
	for _, state := range []string{"range=7d&env=production", "range=7d&env=all"} {
		_, tok := f.share(t, state, false, 0)
		_, key, _ := meta.LookupShare(f.db, tok, time.Now())
		opaque, _ := share.Pseudonym(key, "anonB")
		w := f.get(tok, "journey?person="+opaque)
		if strings.Contains(w.Body.String(), "/before") || !strings.Contains(w.Body.String(), "/pricing") || !strings.Contains(w.Body.String(), `"visit":1`) {
			t.Errorf("%s: journey: %d %s", state, w.Code, w.Body)
		}
		if w := f.get(tok, "visitors"); strings.Contains(w.Body.String(), `"visitsTotal":2`) {
			t.Errorf("%s: visitors: %s", state, w.Body)
		}
	}
}

// Revenue and goals credit a buyer's first visit. When that was before the link's range, the link
// says where the buyer came from, but not which page they opened or how often they came (#369).
func TestShareCreditNamesNoPageFromOutsideTheRange(t *testing.T) {
	old := time.Now().AddDate(0, 0, -20).UnixMilli()
	f := newShareFixtureWith(t, // the buyer's first page is one that somebody else landed on in the range
		store.Event{Type: "pageview", AnonID: "anonA", SessionID: "sa0", Path: "/pricing", UTMSource: "chatgpt.com", TS: old})
	if _, err := f.db.Exec(`INSERT INTO goals (site_id, name, kind, match, created) VALUES ('s', 'Bought', 'event', 'Purchase', 0)`); err != nil {
		t.Fatal(err)
	}
	_, tok := f.share(t, "range=7d", false, 0)
	for _, c := range []struct{ route, want, not string }{
		{"revenue", `"visitsBefore":0`, "/pricing"},
		{"revenue/breakdown?dim=entry", `"key":"(outside this link)"`, "/pricing"},
		{"revenue/breakdown?dim=source", `"key":"ChatGPT"`, "/pricing"},
		{"ai-visibility", `"path":"(outside this link)"`, "/pricing"},
		{"goals/1/detail", `"byVisit":{"first":1,`, "/pricing"},
		{"breakdown?dim=entry", `"key":"/pricing"`, `"revenueMinor":4900`},
	} {
		w := f.get(tok, c.route)
		if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, c.want) || strings.Contains(body, c.not) {
			t.Errorf("%s: %d, want %s and not %s: %s", c.route, w.Code, c.want, c.not, body)
		}
	}
}

// A long journey is cut to the latest visits. For a share link those are the latest ones that it may show, and what it
// leaves out is counted in them too.
func TestShareJourneyIsCutAfterTheFilter(t *testing.T) {
	var evs []store.Event
	now := time.Now().Add(-1000 * time.Hour).UnixMilli()
	for i := range 700 { // 250 visits from India, then 450 from the US
		e := store.Event{Type: "pageview", AnonID: "anonC", SessionID: fmt.Sprintf("v%d", i), Path: "/", Country: "IN", TS: now + int64(i)*3_600_000}
		if i >= 250 {
			e.Country = "US"
		}
		evs = append(evs, e)
	}
	f := newShareFixtureWith(t, evs...)
	_, tok := f.share(t, "range=90d&f=country:IN", false, 0)
	_, key, _ := meta.LookupShare(f.db, tok, time.Now())
	opaque, _ := share.Pseudonym(key, "anonC")
	last, _ := share.Pseudonym(key, "v249")
	var js []query.JourneySession
	if err := json.Unmarshal(f.get(tok, "journey?person="+opaque).Body.Bytes(), &js); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, j := range js {
		total += 1 + j.Skipped
	}
	if len(js) != 200 || total != 250 || js[199].SessionID != last || js[199].Visit != 250 {
		t.Errorf("%d visits listed of %d, want 200 of 250", len(js), total)
	}
}

func TestDashboardJourneyIgnoresFilters(t *testing.T) {
	f := newShareFixtureWith(t, alice2())
	reg, err := sites.Open(f.db)
	if err != nil {
		t.Fatal(err)
	}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	w := get(New(f.db, reg, ist), "/api/journey?site=s&person=alice@example.com&f=country:IN")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"sa2"`) || !strings.Contains(w.Body.String(), `"sa"`) {
		t.Fatalf("dashboard journey lost sessions: %d %s", w.Code, w.Body)
	}
}

func TestShareForcesEnvAndActor(t *testing.T) {
	f := newShareFixtureWith(t, store.Event{Type: "pageview", AnonID: "anonP", SessionID: "sp", Path: "/", Env: "preview"})
	_, tok := f.share(t, "env=production&actor=human", false, 0)
	plain := f.get(tok, "stats?range=7d")
	forced := f.get(tok, "stats?range=7d&env=all&actor=all")
	if plain.Code != 200 || forced.Code != 200 {
		t.Fatalf("%d %d", plain.Code, forced.Code)
	}
	if plain.Body.String() != forced.Body.String() {
		t.Errorf("viewer overrode env/actor:\n%s\n%s", plain.Body, forced.Body)
	}
	_, loose := f.share(t, "env=all&actor=all", false, 0)
	if f.get(loose, "stats?range=7d").Body.String() == f.get(tok, "stats?range=7d").Body.String() {
		t.Errorf("fixture cannot tell env apart; the test proves nothing")
	}
}

func TestShareForcesRangeAndCmp(t *testing.T) {
	f := newShareFixture(t)
	_, tok := f.share(t, "range=30d&cmp=none", false, 0)
	base := f.get(tok, "stats").Body.String()
	for _, extra := range []string{"&env=all", "&actor=all", "&range=7d", "&cmp=prev", "&from=1&to=2"} {
		w := f.get(tok, "stats?x=1"+extra)
		if w.Code != 200 || w.Body.String() != base {
			t.Errorf("viewer override %q changed the share: %d %s vs %s", extra, w.Code, w.Body, base)
		}
	}
}
