package query

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"trail/internal/enrich"
)

const maxAIPages = 50 // pages in the AI visibility report

// aiTouchCol keys a person's first touch by AI source and landing page ("" when the first touch
// was not an AI assistant); it reads firstTouchCTE's ft columns. keySep joins the two parts.
const (
	keySep     = "\x1f"
	aiTouchCol = "CASE WHEN channel='AI' THEN source || char(31) || entry ELSE '' END"
)

// crawlAgg is one window's crawler requests: by step (crawled = training, indexing and general;
// fetched = fetch), by provider and by path.
type crawlAgg struct {
	crawled, fetched         int
	checked, verified        int // requests compared with the operator's IP list, and those found in it
	provCrawled, provFetched map[string]int
	pages                    map[string]*AIPageRow
}

// crawlSteps adds up the rows here and not by GROUP BY, for the reasons in crawlPages.
func crawlSteps(db DB, p Params) (crawlAgg, error) {
	a := crawlAgg{provCrawled: map[string]int{}, provFetched: map[string]int{}, pages: map[string]*AIPageRow{}}
	where, args := crawlWhere(p)
	err := forRows(db, `SELECT bot, path, verified, n, checked, last_ts FROM crawl_hits
WHERE `+where, args, func(r *sql.Rows) error {
		var bot, path string
		var verified bool
		var n, checked int
		var last int64
		if err := r.Scan(&bot, &path, &verified, &n, &checked, &last); err != nil {
			return err
		}
		path = enrich.DecodePath(path)
		prov, cat := crawlerInfo(bot)
		pg := a.pages[path]
		if pg == nil {
			pg = &AIPageRow{Path: path}
			a.pages[path] = pg
		}
		if pg.LastCrawled == nil || last > *pg.LastCrawled {
			pg.LastCrawled = &last
		}
		if cat == "fetch" {
			a.fetched += n
			a.provFetched[prov] += n
			pg.Fetched += n
		} else {
			a.crawled += n
			a.provCrawled[prov] += n
			pg.Crawled += n
		}
		a.checked += checked
		if verified {
			a.verified += checked
		}
		return nil
	})
	if err != nil {
		return a, fmt.Errorf("ai visibility crawls: %w", err)
	}
	return a, nil
}

// crawlStepTotals is crawlSteps for the comparison, which shows only the two totals.
func crawlStepTotals(db DB, p Params) (a crawlAgg, err error) {
	where, args := crawlWhere(p)
	err = forRows(db, `SELECT bot, sum(n) FROM crawl_hits WHERE `+where+` GROUP BY bot`,
		args, func(r *sql.Rows) error {
			var bot string
			var n int
			if err := r.Scan(&bot, &n); err != nil {
				return err
			}
			if _, cat := crawlerInfo(bot); cat == "fetch" {
				a.fetched += n
			} else {
				a.crawled += n
			}
			return nil
		})
	if err != nil {
		return a, fmt.Errorf("ai visibility crawls: %w", err)
	}
	return a, nil
}

// aiVisits is one window's AI referral side: sessions from AI assistants (as AIReferrals counts
// them) and people whose first touch was an AI assistant and who hit the goal (firstTouchColumns,
// as AIReferral.ConvRate), by provider and by landing page.
type aiVisits struct {
	visited, converted          int
	provVisited, provConverted  map[string]int
	pageVisits, pageConversions map[string]int
}

func aiVisitSteps(db DB, p Params, hasGoal bool) (aiVisits, error) {
	v := aiVisits{provVisited: map[string]int{}, provConverted: map[string]int{},
		pageVisits: map[string]int{}, pageConversions: map[string]int{}}
	cte, args, err := base(p)
	if err != nil {
		return v, err
	}
	conv := map[string]int{}
	jobs := []func() error{func() error {
		return forRows(db, groupFor(db, p, cte+sessRows()+`SELECT ai, entry, count(*) FROM ss WHERE ai!='' GROUP BY 1, 2`), args,
			func(r *sql.Rows) error {
				var ai, entry string
				var n int
				if err := r.Scan(&ai, &entry, &n); err != nil {
					return err
				}
				v.visited += n
				v.provVisited[aiProvider(ai)] += n
				if entry != "" {
					v.pageVisits[entry] += n
				}
				return nil
			})
	}}
	if hasGoal {
		jobs = append(jobs, func() error { return firstTouchColumns(db, p, cte, args, aiTouchCol, nil, conv) })
	}
	if err := parallel(jobs...); err != nil {
		return v, fmt.Errorf("ai visits: %w", err)
	}
	for key, n := range conv {
		ai, entry, ok := strings.Cut(key, keySep)
		if !ok || n == 0 {
			continue // not an AI first touch, or nobody converted
		}
		v.converted += n
		v.provConverted[aiProvider(ai)] += n
		v.pageConversions[entry] += n
	}
	return v, nil
}

// AIVisibility is the AI visibility funnel. Every step uses one window (a single day is widened
// to 7 days, as the crawler report): crawled (training, indexing and general crawler requests),
// fetched (fetches for an answer, in requests), cited (no public source, so no number), visited
// (sessions from AI assistants, as AIReferrals) and converted (people whose first touch was an AI
// assistant and who hit the goal, the numerator behind AIReferral.ConvRate). Providers and pages
// join the crawler and referral sides; verifiedShare is measured among the
// requests whose address was compared with the operator's published list (nil when none was).
func AIVisibility(db DB, p Params) (AIVisibilityResult, error) {
	res := AIVisibilityResult{Steps: []AIFunnelStep{}, Providers: []AIProviderRow{}, Pages: []AIPageRow{}}
	if err := needSite(p); err != nil {
		return res, err
	}
	p = crawlWindow(p)
	res.Window, res.IgnoredFilters = p.Win, ignoredFilters(p, "path")
	configured, err := crawlConfigured(db, p.Site)
	if err != nil {
		return res, err
	}
	goal, err := convGoal(db, p.Site, p.Conv)
	if err != nil {
		return res, err
	}
	if goal != nil {
		res.Conv = &ConvRef{GoalID: goal.ID, Name: goal.Name}
	}
	// The steps of both windows are independent: run them side by side.
	var crawls crawlAgg
	var visits aiVisits
	var prevCrawls *crawlAgg
	var prevVisits *aiVisits
	jobs := []func() error{
		func() (err error) { crawls, err = crawlSteps(db, p); return err },
		func() (err error) { visits, err = aiVisitSteps(db, p, goal != nil); return err },
	}
	if pp, ok := p.Prev(); ok {
		prevCrawls, prevVisits = &crawlAgg{}, &aiVisits{}
		jobs = append(jobs,
			func() (err error) { *prevCrawls, err = crawlStepTotals(db, pp); return err },
			func() (err error) { *prevVisits, err = aiVisitSteps(db, pp, goal != nil); return err })
	}
	if err := parallel(jobs...); err != nil {
		return res, err
	}

	step := func(key, unit string, val int, prev func() int, ok bool, missing string) AIFunnelStep {
		s := AIFunnelStep{Key: key, Unit: unit, Status: "ok"}
		if !ok {
			s.Status = missing
			return s
		}
		s.Value = &val
		if prevCrawls != nil {
			n := prev()
			s.Prev = &n
		}
		return s
	}
	res.Steps = []AIFunnelStep{
		step("crawled", "requests", crawls.crawled, func() int { return prevCrawls.crawled }, configured, "not_set_up"),
		step("fetched", "requests", crawls.fetched, func() int { return prevCrawls.fetched }, configured, "not_set_up"),
		{Key: "cited", Unit: "requests", Status: "no_source"},
		step("visited", "sessions", visits.visited, func() int { return prevVisits.visited }, true, ""),
		step("converted", "people", visits.converted, func() int { return prevVisits.converted }, goal != nil, "no_goal"),
	}
	if crawls.checked > 0 {
		share := float64(crawls.verified) / float64(crawls.checked)
		res.VerifiedShare = &share
	}
	res.Providers = aiProviders(crawls, visits, goal != nil)
	res.Pages, res.PagesTotal = aiPages(crawls, visits, goal != nil)
	return res, nil
}

// aiProviders is the union of crawler providers and AI-source providers, busiest first. People can
// convert in the window after an AI visit before it, so converting providers are listed on their own.
func aiProviders(c crawlAgg, v aiVisits, hasGoal bool) []AIProviderRow {
	names := map[string]bool{}
	for _, m := range []map[string]int{c.provCrawled, c.provFetched, v.provVisited, v.provConverted} {
		for k := range m {
			names[k] = true
		}
	}
	out := make([]AIProviderRow, 0, len(names))
	for name := range names {
		row := AIProviderRow{Provider: name, Crawled: c.provCrawled[name], Fetched: c.provFetched[name], Visited: v.provVisited[name]}
		if hasGoal {
			n := v.provConverted[name]
			row.Converted = &n
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Visited != b.Visited {
			return a.Visited > b.Visited
		}
		if a.Fetched != b.Fetched {
			return a.Fetched > b.Fetched
		}
		if a.Crawled != b.Crawled {
			return a.Crawled > b.Crawled
		}
		return a.Provider < b.Provider
	})
	return out
}

// aiPages joins crawled paths with AI-referral landing paths: visits are AI sessions landing on
// the path, conversions the people whose first touch was an AI assistant landing there and who
// hit the goal (also when that visit was before the window). Ranked by fetched, then crawled, then
// visits, then conversions: the top 50, and how many there are.
func aiPages(c crawlAgg, v aiVisits, hasGoal bool) ([]AIPageRow, int) {
	pages := c.pages
	page := func(path string) *AIPageRow {
		if pages[path] == nil {
			pages[path] = &AIPageRow{Path: path}
		}
		return pages[path]
	}
	for path, n := range v.pageVisits {
		page(path).Visits = n
	}
	for path := range v.pageConversions {
		if path != "" {
			page(path)
		}
	}
	before := func(a, b AIPageRow) bool {
		if a.Fetched != b.Fetched {
			return a.Fetched > b.Fetched
		}
		if a.Crawled != b.Crawled {
			return a.Crawled > b.Crawled
		}
		if a.Visits != b.Visits {
			return a.Visits > b.Visits
		}
		if x, y := v.pageConversions[a.Path], v.pageConversions[b.Path]; x != y {
			return x > y
		}
		return a.Path < b.Path
	}
	out := []AIPageRow{}
	for _, pg := range pages {
		out = keepTop(out, maxAIPages, *pg, before)
	}
	for i := range out {
		if hasGoal {
			n := v.pageConversions[out[i].Path]
			out[i].Conversions = &n
		}
	}
	return out, len(pages)
}
