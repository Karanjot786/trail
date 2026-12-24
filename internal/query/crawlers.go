package query

import (
	"cmp"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"trail/internal/enrich"
)

// CrawlerInfo names a crawler's provider and category (training, indexing, fetch, general).
// cmd/trail sets it from internal/crawlers.Lookup; when nil, the bot is its own provider in "general".
var CrawlerInfo func(bot string) (provider, category string)

const maxCrawlPages = 50 // pages in the crawler report

var crawlCategories = []string{"training", "indexing", "fetch", "general"}

func crawlerInfo(bot string) (provider, category string) {
	if CrawlerInfo != nil {
		provider, category = CrawlerInfo(bot)
	}
	if provider == "" {
		provider = bot
	}
	switch category {
	case "training", "indexing", "fetch":
	default:
		category = "general"
	}
	return provider, category
}

// crawlConfigured reports whether the site has ever received crawler data.
func crawlConfigured(db DB, site string) (bool, error) {
	var ok bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM crawl_hits WHERE site_id=?)`, site).Scan(&ok); err != nil {
		return false, fmt.Errorf("crawlers configured: %w", err)
	}
	return ok, nil
}

// crawlWhere is the WHERE clause for p's crawler requests. They are counted by page and by hour,
// so of all filters only path can apply; ignoredFilters names the others.
func crawlWhere(p Params) (string, []any) {
	where, args := "site_id=? AND hour BETWEEN ? AND ?", []any{p.Site, p.From, p.To}
	if path, ok := p.Filters["path"]; ok {
		// Rows of older versions have the path as the crawler wrote it.
		where, args = where+" AND (path=? OR instr(path,'%')>0 AND trail_path(path)=?)", append(args, path, path)
	}
	return where, args
}

// ignoredFilters are the dimensions of p's filters that a report does not apply, sorted; applied
// are those it does.
func ignoredFilters(p Params, applied ...string) []string {
	var out []string
	for dim := range p.Filters {
		if !slices.Contains(applied, dim) {
			out = append(out, dim)
		}
	}
	slices.Sort(out)
	return out
}

// CrawlTotal returns the crawler requests whose hour falls in p's window, and whether crawler ingest is set up.
func CrawlTotal(db DB, p Params) (int, bool, error) {
	ok, err := crawlConfigured(db, p.Site)
	if err != nil || !ok {
		return 0, ok, err
	}
	var n int
	where, args := crawlWhere(p)
	if err := db.QueryRow(`SELECT coalesce(sum(n),0) FROM crawl_hits WHERE `+where, args...).Scan(&n); err != nil {
		return 0, true, fmt.Errorf("crawl total: %w", err)
	}
	return n, true, nil
}

// crawlWindow widens a single-day window to the 7 days that end on it (crawlers visit too rarely for hourly
// buckets), comparing with the 7 days before when the window had a comparison. When the window
// ends inside its last day (Today ends at now), the comparison ends at the same time of day on
// its own last day, as ResolveWindow does for every running range: 7 whole days against 6 days
// and a morning showed a fall that shrank until midnight.
func crawlWindow(p Params) Params {
	if bucketKind(p) != "hour" {
		return p
	}
	loc := p.TZ
	if loc == nil {
		loc = time.UTC
	}
	end := time.UnixMilli(p.To).In(loc)
	start := dayAt(end, -6)
	hadPrev := p.Win.PrevFrom != nil
	w := p.Win
	w.Key, w.Label, w.Bucket = "7d", "Last 7 days", "day"
	if !sameDay(end, time.UnixMilli(nowMs(p)).In(loc)) { // a day that is over: the seven days up to it
		w.Key, w.Label = "c:"+start.Format(time.DateOnly)+"~"+end.Format(time.DateOnly), RangeLabel(start, end)
	}
	w.From, w.To = start.UnixMilli(), p.To
	w.PrevFrom, w.PrevTo = nil, nil
	w.Basis = Basis{Text: "no comparison", Short: "no comparison", None: true}
	if hadPrev {
		pf := dayAt(start, -7).UnixMilli()
		pt := start.UnixMilli() - 1
		text := "vs the previous 7 days"
		if p.To < endMs(end) {
			// Never before the comparison's last day begins (the clock time may not exist on a day
			// that starts late), never past its end.
			last := dayAt(start, -1)
			pt = min(max(clockOn(last, end).UnixMilli(), last.UnixMilli()), pt)
			text += " up to " + end.Format("15:04")
		}
		w.PrevFrom, w.PrevTo = &pf, &pt
		w.Basis = Basis{Text: text, Short: "vs previous 7 days", Why: "a single day is widened to the 7 days that end on it"}
	}
	starts := bucketStarts(w.From, w.To, "day", loc)
	w.LastBucket = max(bucketAt(starts, nowMs(p)), 0)
	if nowMs(p) > w.To {
		w.LastBucket = len(starts) - 1
	}
	p.Win, p.From, p.To = w, w.From, w.To
	return p
}

// Crawlers returns the AI crawler report: requests by category, provider and crawler (with the
// comparison window's numbers), a per-bucket series by category and the top 50 pages.
func Crawlers(db DB, p Params) (CrawlersResult, error) {
	res := CrawlersResult{Categories: []CrawlCategoryRow{}, Providers: []CrawlProvider{}, Series: []CrawlPoint{}, Pages: []CrawlPage{}}
	if err := needSite(p); err != nil {
		return res, err
	}
	p = crawlWindow(p)
	res.Window, res.IgnoredFilters = p.Win, ignoredFilters(p, "path")
	where, args := crawlWhere(p)
	ok, err := crawlConfigured(db, p.Site)
	if err != nil {
		return res, err
	}
	res.Configured = ok

	starts := bucketStarts(p.From, p.To, bucketKind(p), p.TZ)
	res.Series = make([]CrawlPoint, len(starts))
	for i, t := range starts {
		res.Series[i] = CrawlPoint{T: t}
	}
	byBot := map[string]int{}
	byCat := map[string]int{}
	err = forRows(db, `SELECT hour, bot, sum(n) FROM crawl_hits WHERE `+where+` GROUP BY hour, bot`,
		args, func(r *sql.Rows) error {
			var hour int64
			var bot string
			var n int
			if err := r.Scan(&hour, &bot, &n); err != nil {
				return err
			}
			_, cat := crawlerInfo(bot)
			res.Total += n
			byBot[bot] += n
			byCat[cat] += n
			if i := bucketAt(starts, hour); i >= 0 {
				pt := &res.Series[i]
				switch cat {
				case "training":
					pt.Training += n
				case "indexing":
					pt.Indexing += n
				case "fetch":
					pt.Fetch += n
				default:
					pt.General += n
				}
			}
			return nil
		})
	if err != nil {
		return res, fmt.Errorf("crawlers: %w", err)
	}

	var prevBot, prevCat map[string]int
	if pp, has := p.Prev(); has && ok {
		prevBot, prevCat = map[string]int{}, map[string]int{}
		total := 0
		where, args := crawlWhere(pp)
		err = forRows(db, `SELECT bot, sum(n) FROM crawl_hits WHERE `+where+` GROUP BY bot`,
			args, func(r *sql.Rows) error {
				var bot string
				var n int
				if err := r.Scan(&bot, &n); err != nil {
					return err
				}
				_, cat := crawlerInfo(bot)
				prevBot[bot] += n
				prevCat[cat] += n
				total += n
				return nil
			})
		if err != nil {
			return res, fmt.Errorf("crawlers prev: %w", err)
		}
		res.PrevTotal = &total
	}
	prevOf := func(m map[string]int, k string) *int {
		if m == nil {
			return nil
		}
		v := m[k]
		return &v
	}
	for _, c := range crawlCategories {
		res.Categories = append(res.Categories, CrawlCategoryRow{Key: c, Requests: byCat[c], Prev: prevOf(prevCat, c)})
	}

	bots := map[string]bool{}
	for b := range byBot {
		bots[b] = true
	}
	for b := range prevBot {
		bots[b] = true
	}
	providers := map[string]*CrawlProvider{}
	provTotal := map[string]int{}
	for b := range bots {
		prov, cat := crawlerInfo(b)
		cp := providers[prov]
		if cp == nil {
			cp = &CrawlProvider{Provider: prov, Crawlers: []CrawlerRow{}}
			providers[prov] = cp
		}
		cp.Crawlers = append(cp.Crawlers, CrawlerRow{Name: b, Category: cat, Requests: byBot[b], Prev: prevOf(prevBot, b)})
		provTotal[prov] += byBot[b]
	}
	for _, cp := range providers {
		sort.Slice(cp.Crawlers, func(i, j int) bool {
			if cp.Crawlers[i].Requests != cp.Crawlers[j].Requests {
				return cp.Crawlers[i].Requests > cp.Crawlers[j].Requests
			}
			return cp.Crawlers[i].Name < cp.Crawlers[j].Name
		})
		res.Providers = append(res.Providers, *cp)
	}
	sort.Slice(res.Providers, func(i, j int) bool {
		a, b := res.Providers[i].Provider, res.Providers[j].Provider
		if provTotal[a] != provTotal[b] {
			return provTotal[a] > provTotal[b]
		}
		return a < b
	})

	if res.Pages, res.PagesTotal, err = crawlPages(db, p, res.Total); err != nil {
		return res, err
	}
	return res, nil
}

// crawlPages ranks paths by crawler requests, naming each path's busiest crawler: the top 50, and
// how many there are.
func crawlPages(db DB, p Params, total int) ([]CrawlPage, int, error) {
	type botCount struct {
		bot string
		n   int
	}
	type agg struct {
		n    int
		last int64
		bots []botCount // a page has few crawlers
	}
	byPath := map[string]*agg{}
	// The rows are added up here and not by GROUP BY: with some 400,000 paths that is four times as fast, and
	// the rows of older versions can spell one path in several ways.
	where, args := crawlWhere(p)
	err := forRows(db, `SELECT path, bot, n, last_ts FROM crawl_hits WHERE `+where,
		args, func(r *sql.Rows) error {
			var path, bot string
			var n int
			var last int64
			if err := r.Scan(&path, &bot, &n, &last); err != nil {
				return err
			}
			path = enrich.DecodePath(path)
			a := byPath[path]
			if a == nil {
				a = &agg{}
				byPath[path] = a
			}
			a.n += n
			a.last = max(a.last, last)
			if i := slices.IndexFunc(a.bots, func(b botCount) bool { return b.bot == bot }); i >= 0 {
				a.bots[i].n += n
			} else {
				a.bots = append(a.bots, botCount{bot, n})
			}
			return nil
		})
	if err != nil {
		return nil, 0, fmt.Errorf("crawl pages: %w", err)
	}
	out := []CrawlPage{}
	for path, a := range byPath {
		out = keepTop(out, maxCrawlPages, CrawlPage{Path: path, Requests: a.n, LastSeen: a.last}, func(x, y CrawlPage) bool {
			return x.Requests > y.Requests || x.Requests == y.Requests && x.Path < y.Path
		})
	}
	for i := range out {
		pg := &out[i]
		if total > 0 {
			pg.Share = float64(pg.Requests) / float64(total)
		}
		top := slices.MinFunc(byPath[pg.Path].bots, func(a, b botCount) int {
			return cmp.Or(b.n-a.n, strings.Compare(a.bot, b.bot))
		})
		pg.Crawler = top.bot
		pg.Crawlers = len(byPath[pg.Path].bots)
		pg.Provider, pg.Category = crawlerInfo(top.bot)
	}
	return out, len(byPath), nil
}

// keepTop adds x to top, the first k rows seen so far in the order of before. Sorting hundreds of thousands
// of rows to show 50 takes longer than reading them.
func keepTop[T any](top []T, k int, x T, before func(x, y T) bool) []T {
	i := sort.Search(len(top), func(i int) bool { return before(x, top[i]) })
	if i == k {
		return top
	}
	return slices.Insert(top[:min(len(top), k-1)], i, x)
}
