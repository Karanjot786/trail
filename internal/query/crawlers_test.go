package query

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func hit(t *testing.T, db *sql.DB, hourMs int64, bot, path string, n int) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, n, last_ts) VALUES('s',?,?,?,200,?,?)`,
		hourMs, bot, path, n, hourMs+minute); err != nil {
		t.Fatal(err)
	}
}

func withCrawlerInfo(t *testing.T) {
	t.Helper()
	old := CrawlerInfo
	CrawlerInfo = func(bot string) (string, string) {
		switch bot {
		case "GPTBot":
			return "OpenAI", "training"
		case "OAI-SearchBot":
			return "OpenAI", "indexing"
		case "ChatGPT-User":
			return "OpenAI", "fetch"
		case "ClaudeBot":
			return "Anthropic", "training"
		}
		return "", ""
	}
	t.Cleanup(func() { CrawlerInfo = old })
}

func TestCrawlersNotConfigured(t *testing.T) {
	db := fixture(t, pv("A", "a1", "/", t0))
	c, err := Crawlers(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if c.Configured || c.Total != 0 || c.PrevTotal != nil || len(c.Providers) != 0 || len(c.Pages) != 0 || c.Providers == nil || c.Pages == nil {
		t.Fatalf("got %+v", c)
	}
	if len(c.Categories) != 4 || len(c.Series) != 31 {
		t.Fatalf("categories %d series %d", len(c.Categories), len(c.Series))
	}
	n, ok, err := CrawlTotal(db, Params{Site: "s", To: t0})
	if err != nil || ok || n != 0 {
		t.Fatalf("total %d %v %v", n, ok, err)
	}
}

func TestCrawlersByCategoryAndProvider(t *testing.T) {
	withCrawlerInfo(t)
	db := fixture(t)
	hit(t, db, t0, "GPTBot", "/docs", 10)
	hit(t, db, t0, "GPTBot", "/", 2)
	hit(t, db, t0+hour, "OAI-SearchBot", "/docs", 3)
	hit(t, db, t0, "ClaudeBot", "/", 5)
	hit(t, db, t0, "WeirdBot", "/x", 1)
	hit(t, db, t0-35*day, "GPTBot", "/docs", 4) // previous window
	c, err := Crawlers(db, thirtyDays())
	if err != nil {
		t.Fatal(err)
	}
	if !c.Configured || c.Total != 21 || c.PrevTotal == nil || *c.PrevTotal != 4 {
		t.Fatalf("totals %+v", c)
	}
	want := map[string]int{"training": 17, "indexing": 3, "fetch": 0, "general": 1}
	for _, cat := range c.Categories {
		if cat.Requests != want[cat.Key] || cat.Prev == nil {
			t.Fatalf("categories %+v", c.Categories)
		}
	}
	if c.Providers[0].Provider != "OpenAI" || len(c.Providers[0].Crawlers) != 2 || c.Providers[0].Crawlers[0].Name != "GPTBot" ||
		*c.Providers[0].Crawlers[0].Prev != 4 || c.Providers[2].Provider != "WeirdBot" {
		t.Fatalf("providers %+v", c.Providers)
	}
	if c.Pages[0].Path != "/docs" || c.Pages[0].Requests != 13 || c.Pages[0].Crawler != "GPTBot" || c.Pages[0].Crawlers != 2 || c.Pages[0].Provider != "OpenAI" ||
		c.Pages[0].LastSeen != t0+hour+minute {
		t.Fatalf("pages %+v", c.Pages)
	}
	var series int
	for _, pt := range c.Series {
		series += pt.Training + pt.Indexing + pt.Fetch + pt.General
	}
	if series != 21 {
		t.Fatalf("series sum %d", series)
	}
}

func TestCrawlTotalMatchesReport(t *testing.T) {
	db := fixture(t)
	hit(t, db, t0, "GPTBot", "/", 7)
	hit(t, db, t0-3*day, "ClaudeBot", "/", 4)
	hit(t, db, t0-90*day, "ClaudeBot", "/", 100)
	p := thirtyDays()
	c, err := Crawlers(db, p)
	if err != nil {
		t.Fatal(err)
	}
	n, ok, err := CrawlTotal(db, p)
	if err != nil || !ok || n != c.Total || n != 11 {
		t.Fatalf("total %d report %d ok %v err %v", n, c.Total, ok, err)
	}
}

func TestCrawlersSingleDayWidens(t *testing.T) {
	db := fixture(t)
	hit(t, db, t0-5*day, "GPTBot", "/", 3)
	from := time.Date(2026, 11, 19, 0, 0, 0, 0, ist).UnixMilli()
	p := b3Win(from, from+day-1, from-day, from-1)
	p.Win.Bucket = "hour"
	c, err := Crawlers(db, p)
	if err != nil {
		t.Fatal(err)
	}
	wantFrom := time.Date(2026, 11, 13, 0, 0, 0, 0, ist).UnixMilli()
	if c.Window.From != wantFrom || c.Window.To != from+day-1 || c.Window.Bucket != "day" || len(c.Series) != 7 {
		t.Fatalf("window %+v series %d", c.Window, len(c.Series))
	}
	if c.Total != 3 || c.Window.PrevFrom == nil || *c.Window.PrevTo != wantFrom-1 {
		t.Fatalf("total %d window %+v", c.Total, c.Window)
	}
}

// A crawler request has a page and nothing else to filter by: a page filter applies to the
// crawler numbers, and the reports name the filters that did not (#272). They were ignored
// without a word, so a funnel compared the whole site's crawls with one country's visits.
func TestCrawlerReportsApplyThePageFilterAndNameTheRest(t *testing.T) {
	withCrawlerInfo(t)
	db := fixture(t, landing("A", "a1", "/docs", "chatgpt.com", t0), landing("B", "b1", "/", "chatgpt.com", t0))
	hit(t, db, t0, "GPTBot", "/docs", 10)
	hit(t, db, t0, "ChatGPT-User", "/docs", 4)
	hit(t, db, t0, "GPTBot", "/", 100)
	hit(t, db, t0-35*day, "GPTBot", "/docs", 3)
	hit(t, db, t0-35*day, "GPTBot", "/", 50)
	for _, c := range []struct {
		filters        map[string]string
		total, prev    int
		crawled, visit int
		ignored        string
	}{
		{nil, 114, 53, 110, 2, "[]"},
		{map[string]string{"path": "/docs"}, 14, 3, 10, 1, "[]"},
		{map[string]string{"path": "/none"}, 0, 0, 0, 0, "[]"},
		{map[string]string{"country": "ZZ", "device": "mobile"}, 114, 53, 110, 0, "[country device]"},
		{map[string]string{"country": "IN", "path": "/docs"}, 14, 3, 10, 1, "[country]"},
	} {
		p := thirtyDays()
		p.Filters = c.filters
		cr, err := Crawlers(db, p)
		if err != nil {
			t.Fatal(err)
		}
		pages := 0
		for _, pg := range cr.Pages {
			pages += pg.Requests
		}
		if !cr.Configured || cr.Total != c.total || *cr.PrevTotal != c.prev || pages != c.total || fmt.Sprint(cr.IgnoredFilters) != c.ignored {
			t.Errorf("crawlers %v: %d vs %d, pages %d, ignored %v; want %+v", c.filters, cr.Total, *cr.PrevTotal, pages, cr.IgnoredFilters, c)
		}
		if n, ok, err := CrawlTotal(db, p); err != nil || !ok || n != c.total {
			t.Errorf("total %v: %d %v %v, want %d", c.filters, n, ok, err, c.total)
		}
		v, err := AIVisibility(db, p)
		if err != nil {
			t.Fatal(err)
		}
		if *v.Steps[0].Value != c.crawled || *v.Steps[3].Value != c.visit || fmt.Sprint(v.IgnoredFilters) != c.ignored {
			t.Errorf("ai visibility %v: crawled %d, visited %d, ignored %v; want %+v", c.filters, *v.Steps[0].Value, *v.Steps[3].Value, v.IgnoredFilters, c)
		}
		a, err := Agents(db, p)
		if err != nil || len(a.IgnoredFilters) != len(c.filters) {
			t.Errorf("agents %v: ignored %v, %v; want every filter", c.filters, a.IgnoredFilters, err)
		}
	}
}
