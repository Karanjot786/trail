package query

import (
	"database/sql"
	"testing"
	"time"

	"trail/internal/store"
)

// hitV inserts n crawler requests in one hour, verified or not.
func hitV(t *testing.T, db *sql.DB, hourMs int64, bot, path string, n int, verified bool) {
	t.Helper()
	hitChecked(t, db, hourMs, bot, path, n, verified, n)
}

// hitChecked is hitV with checked of the requests compared with the operator's list.
func hitChecked(t *testing.T, db *sql.DB, hourMs int64, bot, path string, n int, verified bool, checked int) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, verified, n, last_ts, checked) VALUES('s',?,?,?,2,?,?,?,?)`,
		hourMs, bot, path, verified, n, hourMs+minute, checked); err != nil {
		t.Fatal(err)
	}
}

// aiFixture is AI referral visits (two from ChatGPT, one from Claude; A converts) plus a person
// from search, with crawls of /docs and /pricing.
func aiFixture(t *testing.T) *sql.DB {
	t.Helper()
	sg := custom("A", "a1", "Signup", t0+2*minute)
	db := fixture(t,
		landing("A", "a1", "/docs", "chatgpt.com", t0), sg,
		landing("B", "b1", "/pricing", "chatgpt.com", t0+hour),
		landing("B", "b2", "/", "www.google.com", t0+2*hour),
		landing("C", "c1", "/docs", "claude.ai", t0+3*hour),
		landing("D", "d1", "/", "www.google.com", t0),
	)
	withCrawlerInfo(t)
	hitV(t, db, t0, "GPTBot", "/docs", 30, true)
	hitV(t, db, t0, "GPTBot", "/docs", 10, false)
	hitV(t, db, t0, "ChatGPT-User", "/docs", 6, true)
	hitChecked(t, db, t0, "ClaudeBot", "/pricing", 7, false, 0)
	return db
}

func steps(r AIVisibilityResult) map[string]AIFunnelStep {
	m := map[string]AIFunnelStep{}
	for _, s := range r.Steps {
		m[s.Key] = s
	}
	return m
}

func val(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func TestAIVisibilityMatchesReports(t *testing.T) {
	db := aiFixture(t)
	mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	p := thirtyDays()
	r, err := AIVisibility(db, p)
	if err != nil {
		t.Fatal(err)
	}
	s := steps(r)
	c, err := Crawlers(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if val(s["crawled"].Value)+val(s["fetched"].Value) != c.Total || val(s["fetched"].Value) != 6 {
		t.Fatalf("crawled %v fetched %v total %d", val(s["crawled"].Value), val(s["fetched"].Value), c.Total)
	}
	refs, err := AIReferrals(db, p)
	if err != nil {
		t.Fatal(err)
	}
	sessions, numer := 0, 0.0
	for _, a := range refs {
		sessions += a.Sessions
		numer += *a.ConvRate * float64(a.Visitors)
	}
	if val(s["visited"].Value) != sessions || sessions != 3 {
		t.Fatalf("visited %d, AIReferrals sessions %d", val(s["visited"].Value), sessions)
	}
	if val(s["converted"].Value) != int(numer+0.5) || numer < 0.5 {
		t.Fatalf("converted %d, AIReferrals numerator %v", val(s["converted"].Value), numer)
	}
	if s["cited"].Value != nil || s["cited"].Status != "no_source" || s["visited"].Unit != "sessions" || s["converted"].Unit != "people" {
		t.Fatalf("steps %+v", r.Steps)
	}
	var crawled, fetched, visited, converted int
	for _, pr := range r.Providers {
		crawled += pr.Crawled
		fetched += pr.Fetched
		visited += pr.Visited
		converted += val(pr.Converted)
	}
	if crawled != val(s["crawled"].Value) || fetched != val(s["fetched"].Value) || visited != sessions || converted != 1 {
		t.Fatalf("providers %+v", r.Providers)
	}
	if r.Providers[0].Provider != "OpenAI" || r.Providers[0].Visited != 2 || r.Providers[0].Fetched != 6 {
		t.Fatalf("top provider %+v", r.Providers[0])
	}
	if r.Conv == nil || r.Conv.Name != "Signup" {
		t.Fatalf("conv %+v", r.Conv)
	}
}

func TestAIVisibilityNotSetUp(t *testing.T) {
	db := fixture(t, landing("A", "a1", "/docs", "chatgpt.com", t0))
	r, err := AIVisibility(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	s := steps(r)
	for _, k := range []string{"crawled", "fetched"} {
		if s[k].Status != "not_set_up" || s[k].Value != nil || s[k].Prev != nil {
			t.Fatalf("%s %+v", k, s[k])
		}
	}
	if val(s["visited"].Value) != 1 || s["visited"].Status != "ok" {
		t.Fatalf("visited %+v", s["visited"])
	}
	if r.VerifiedShare != nil {
		t.Fatalf("verifiedShare %v", *r.VerifiedShare)
	}
}

func TestAIVisibilityNoGoal(t *testing.T) {
	r, err := AIVisibility(aiFixture(t), thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	s := steps(r)
	if s["converted"].Status != "no_goal" || s["converted"].Value != nil || r.Conv != nil {
		t.Fatalf("converted %+v conv %+v", s["converted"], r.Conv)
	}
	for _, pr := range r.Providers {
		if pr.Converted != nil {
			t.Fatalf("provider %+v", pr)
		}
	}
	for _, pg := range r.Pages {
		if pg.Conversions != nil {
			t.Fatalf("page %+v", pg)
		}
	}
}

func TestAIVisibilityWidensSingleDay(t *testing.T) {
	db := aiFixture(t)
	hitV(t, db, t0-5*day, "GPTBot", "/", 3, false)
	from := time.Date(2026, 11, 19, 0, 0, 0, 0, ist).UnixMilli()
	p := b3Win(from, from+day-1, from-day, from-1)
	p.Win.Bucket = "hour"
	r, err := AIVisibility(db, p)
	if err != nil {
		t.Fatal(err)
	}
	wantFrom := time.Date(2026, 11, 13, 0, 0, 0, 0, ist).UnixMilli()
	if r.Window.From != wantFrom || r.Window.Bucket != "day" {
		t.Fatalf("window %+v", r.Window)
	}
	s := steps(r)
	if val(s["crawled"].Value) != 50 || val(s["visited"].Value) != 3 {
		t.Fatalf("crawled %d visited %d", val(s["crawled"].Value), val(s["visited"].Value))
	}
}

func TestAIVisibilityWidensVisits(t *testing.T) {
	db := fixture(t, landing("E", "e1", "/docs", "perplexity.ai", t0-3*day), landing("F", "f1", "/", "claude.ai", t0))
	from := time.Date(2026, 11, 19, 0, 0, 0, 0, ist).UnixMilli()
	p := b3Win(from, from+day-1, from-day, from-1)
	p.Win.Bucket = "hour"
	r, err := AIVisibility(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if v := val(steps(r)["visited"].Value); v != 2 {
		t.Fatalf("visited %d, want both visits of the widened week", v)
	}
}

func TestAIVisibilityVerifiedShare(t *testing.T) {
	r, err := AIVisibility(aiFixture(t), thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	// GPTBot 30 verified + 10 not, ChatGPT-User 6 verified; the ClaudeBot requests were not checked.
	if r.VerifiedShare == nil || *r.VerifiedShare != 36.0/46.0 {
		t.Fatalf("verifiedShare %v", r.VerifiedShare)
	}
}

func TestAIVisibilityPagesJoin(t *testing.T) {
	db := fixture(t, landing("A", "a1", "/guide", "chatgpt.com", t0), custom("A", "a1", "Signup", t0+minute))
	withCrawlerInfo(t)
	mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	hitV(t, db, t0, "GPTBot", "/guide", 40, false)
	hitV(t, db, t0, "ChatGPT-User", "/guide", 6, false)
	hitV(t, db, t0, "GPTBot", "/other", 2, false)
	r, err := AIVisibility(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	pg := r.Pages[0]
	if pg.Path != "/guide" || pg.Crawled != 40 || pg.Fetched != 6 || pg.Visits != 1 || val(pg.Conversions) != 1 ||
		pg.LastCrawled == nil || *pg.LastCrawled != t0+minute {
		t.Fatalf("page %+v", pg)
	}
	if len(r.Pages) != 2 || r.Pages[1].Path != "/other" || r.Pages[1].Visits != 0 || val(r.Pages[1].Conversions) != 0 {
		t.Fatalf("pages %+v", r.Pages)
	}
}

// The share is over the requests that were really compared with an operator's list: whatever the crawler, and never
// over requests nobody checked (a local log import, no address, lists off, rows from before checked existed).
func TestAIVisibilityShareOnlyOfChecked(t *testing.T) {
	db := aiFixture(t)
	if _, err := db.Exec(`DELETE FROM crawl_hits`); err != nil {
		t.Fatal(err)
	}
	share := func() *float64 {
		t.Helper()
		r, err := AIVisibility(db, thirtyDays())
		if err != nil {
			t.Fatal(err)
		}
		return r.VerifiedShare
	}
	h := int64(t0)
	hitChecked(t, db, h, "GPTBot", "/a", 40, false, 0)
	hitChecked(t, db, h, "PerplexityBot", "/a", 40, true, 0) // from an older version
	if s := share(); s != nil {
		t.Fatalf("share %v although nothing was checked", *s)
	}
	hitChecked(t, db, h, "ClaudeBot", "/a", 3, true, 3)
	if s := share(); s == nil || *s != 1 {
		t.Fatalf("share %v with three verified ClaudeBot requests, want 1", s)
	}
	hitChecked(t, db, h, "GPTBot", "/b", 5, false, 1)
	if s := share(); s == nil || *s != 0.75 {
		t.Fatalf("share %v with 3 of 4 checked requests verified, want 0.75", s)
	}
}

// Six people came from Claude before the window and converted in it: the funnel counts them, so the
// provider and the page they landed on are listed, although neither had a visit in the window (#479).
func TestAIVisibilityListsConvertersFromEarlierVisits(t *testing.T) {
	var evs []store.Event
	for _, a := range []string{"A", "B", "C", "D", "E", "F"} {
		evs = append(evs, landing(a, a+"1", "/docs", "claude.ai", t0-32*day),
			landing(a, a+"2", "/", "", t0), custom(a, a+"2", "Signup", t0+minute))
	}
	evs = append(evs, landing("G", "g1", "/old", "chatgpt.com", t0-32*day), pv("G", "g2", "/", t0)) // never converted
	db := fixture(t, evs...)
	mustGoal(t, db, Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	r, err := AIVisibility(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if got := val(steps(r)["converted"].Value); got != 6 {
		t.Fatalf("converted %d", got)
	}
	if len(r.Providers) != 1 || r.Providers[0].Provider != "Anthropic" || r.Providers[0].Visited != 0 || val(r.Providers[0].Converted) != 6 {
		t.Errorf("providers %+v", r.Providers)
	}
	if len(r.Pages) != 1 || r.Pages[0].Path != "/docs" || r.Pages[0].Visits != 0 || val(r.Pages[0].Conversions) != 6 {
		t.Errorf("pages %+v", r.Pages)
	}
}

// Crawler requests stored before paths were decoded count for the page they asked for.
func TestCrawledPagesJoinWhateverTheEncoding(t *testing.T) {
	db := fixture(t, landing("A", "a1", "/@ann/x", "chatgpt.com", t0))
	withCrawlerInfo(t)
	hitV(t, db, t0, "GPTBot", "/%40ann/x", 5, false)
	hitV(t, db, t0, "ChatGPT-User", "/@ann/x", 3, false)
	c, err := Crawlers(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Pages) != 1 || c.Pages[0].Path != "/@ann/x" || c.Pages[0].Requests != 8 || c.Pages[0].Crawler != "GPTBot" {
		t.Errorf("crawler pages: %+v", c.Pages)
	}
	v, err := AIVisibility(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Pages) != 1 || v.Pages[0].Crawled != 5 || v.Pages[0].Fetched != 3 || v.Pages[0].Visits != 1 {
		t.Errorf("AI pages: %+v", v.Pages)
	}
	p := thirtyDays()
	p.Filters = map[string]string{"path": "/@ann/x"}
	if n, _, err := CrawlTotal(db, p); err != nil || n != 8 {
		t.Errorf("filtered by the page: %d %v", n, err)
	}
}
