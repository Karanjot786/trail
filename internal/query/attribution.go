package query

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// goalHitCond is true when events row x is a hit of goals row g: an event goal matches the
// name of an event or of a submitted form (data-forms; "Outbound link" is every outbound click, as in the Events list), a page goal the exact path or, when it ends in *, the path prefix (case-sensitive).
const goalHitCond = `((g.kind='event' AND CASE WHEN g.match='` + outboundName + `' THEN x.type='outbound'
    ELSE x.type IN ('event','form') AND x.name<>'' AND x.name=g.match END) OR
  (g.kind='page' AND x.type='pageview' AND (CASE WHEN substr(g.match,-1)='*'
    THEN substr(x.path,1,length(g.match)-1)=substr(g.match,1,length(g.match)-1) ELSE x.path=g.match END)))`

// pvPeople limits a converter count to people with a pageview in the window, the same people the
// rate denominators count, so a rate never exceeds 1.
//
// One rule for every goal number, on every screen:
//   - conversions are hits: every row that matches the goal, whoever sent it;
//   - converters (a goal's "visitors") are the people among them who are visitors of the window,
//     that is, who have a pageview in it. Someone who converts in a tab opened before the window
//     adds a conversion and no converter;
//   - a rate is converters over visitors, both from the same people.
const pvPeople = `person IN (SELECT person FROM ev WHERE type='pageview')`

// goalWhere is the condition (over ev rows) for hits of g, with its arguments.
func goalWhere(g Goal) (string, []any) {
	switch {
	case g.Kind == "event":
		return eventWhere(g.Match)
	case strings.HasSuffix(g.Match, "*"):
		prefix := strings.TrimSuffix(g.Match, "*")
		return "type='pageview' AND substr(path,1,length(?))=?", []any{prefix, prefix}
	}
	return "type='pageview' AND path=?", []any{g.Match}
}

// convGoal returns goal id of site, or the site's first goal when id is 0 or unknown; nil without goals.
func convGoal(db DB, site string, id int64) (*Goal, error) {
	var g Goal
	err := db.QueryRow(`SELECT id, name, kind, match FROM goals WHERE site_id=? ORDER BY id=? DESC, id LIMIT 1`, site, id).
		Scan(&g.ID, &g.Name, &g.Kind, &g.Match)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("conversion goal: %w", err)
	}
	return &g, nil
}

// prevParams is the comparison period of p. A resolved window (Win.Key set) uses Win.Prev*;
// a legacy from/to request compares with the equal-length span just before.
func prevParams(p Params) (Params, bool) {
	if p.Win.Key != "" {
		return p.Prev()
	}
	q := p
	q.From, q.To = p.From-(p.To-p.From), p.From-1
	return q, true
}

// withoutGoalFilter drops the goal filter, so conversion rates keep their denominator.
func withoutGoalFilter(p Params) (Params, bool) {
	if _, ok := p.Filters["goal"]; !ok {
		return p, false
	}
	q := p
	q.Filters = make(map[string]string, len(p.Filters))
	for k, v := range p.Filters {
		if k != "goal" {
			q.Filters[k] = v
		}
	}
	return q, true
}

// FirstTouch builds the first-touch attribution CTE fragment
//
//	ft(person, source, channel, campaign, entry, country, device)
//
// from the landing pageview of each listed person's first session ever (all time, same env,
// bots excluded). persons is a SQL subquery returning a column named person, and args are its
// arguments. Append ", "+cte after base()'s CTE (it reads base's idm) and outArgs after base's args.
// Only the persons in the subquery are scanned, through events_site_anon_ts.
func FirstTouch(db DB, p Params, persons string, args []any) (cte string, outArgs []any) {
	_ = db // the fragment is pure SQL; db is kept for the contract signature
	entry := "f.path"
	if p.Shared { // the rule of hideOutside
		entry = fmt.Sprintf("CASE WHEN f.ts>=%d AND f.session_id IN (SELECT session_id FROM ev) THEN f.path ELSE '%s' END", p.From, outsideLink)
	}
	return firstTouchCTE(p, "ft", `source, channel, campaign, entry, country, device`,
		sourceNameExpr+` AS source, `+channelExpr+` AS channel, f.utm_campaign AS campaign, `+entry+` AS entry,
    f.country AS country, f.device AS device`, persons, args)
}

// firstTouchCTE builds name(person, cols…) from each listed person's first pageview ever;
// sel computes cols over events row f (unqualified columns resolve to f).
func firstTouchCTE(p Params, name, cols, sel, persons string, args []any) (string, []any) {
	env := ""
	out := []any{p.Site}
	if p.Env != "" && p.Env != "all" {
		env = " AND f.env=?"
		out = append(out, p.Env)
	}
	out = append(out, args...)
	out = append(out, args...)
	return name + ` AS (SELECT person, ` + cols + ` FROM (
  SELECT COALESCE(m.user_id, f.anon_id) AS person, ` + sel + `,
    row_number() OVER (PARTITION BY COALESCE(m.user_id, f.anon_id) ORDER BY f.ts, f.session_id) AS rn
  FROM events f LEFT JOIN idm m ON m.anon_id=f.anon_id
  WHERE f.site_id=? AND ` + actorCond(p, "f") + ` AND f.type='pageview'` + env + `
    AND f.anon_id IN (SELECT anon_id FROM idm WHERE user_id IN (` + persons + `)
      UNION ALL SELECT person FROM (` + persons + `))
) WHERE rn=1)
`, out
}

// SiteFeatures reports which optional screens a site has data for: revenue when it ever sent a
// Purchase, crawlers when any crawler request was ingested, and the site's currency (SiteCurrency).
func SiteFeatures(db DB, site string) (Features, error) {
	f := Features{Currency: "USD"}
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM events WHERE site_id=? AND `+purchaseWhere+`),
  EXISTS(SELECT 1 FROM crawl_hits WHERE site_id=?)`, site, site).Scan(&f.Revenue, &f.Crawlers)
	if err != nil {
		return f, fmt.Errorf("site features: %w", err)
	}
	if !f.Revenue {
		return f, nil
	}
	if f.Currency, err = SiteCurrency(db, site); err != nil {
		return f, err
	}
	return f, nil
}

// SiteCurrency is the one currency a site's money is reported in: the currency most of its
// purchases use (people's purchases, over all time and in every environment; a tie goes to the
// first code in the alphabet), and USD while it has none. A refund is
// no purchase and does not count here either. Every report adds up the purchases in
// this currency only and counts the others apart, so an amount never mixes currencies and means
// the same in every range, filter and comparison period. It is the currency in /api/sites.
//
// Finding it reads every purchase the site ever made (through events_site_name_ts, so the cost
// follows the site's purchases, not its events), and every money report asks for it. The answer
// is therefore remembered for currencyLife per database and site: a report on 7 days must not
// read the whole sales history on every call. A site whose majority changes shows the new
// currency within that time. A site without purchases is asked every time, which reads nothing,
// so its first purchase counts at once.
func SiteCurrency(db DB, site string) (string, error) {
	key := currencyKey{rootDB(db), site}
	if key.db != nil {
		if cur, ok := currencies.get(key); ok {
			return cur, nil
		}
	}
	var cur string
	err := db.QueryRow(`SELECT `+currencyExpr+` FROM events WHERE site_id=? AND `+peopleOnly("events")+` AND `+purchaseWhere+`
  GROUP BY 1 ORDER BY sum(`+amountMinorExpr+`>=0) DESC, 1 LIMIT 1`, site).Scan(&cur)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "USD", nil
	case err != nil:
		return "", fmt.Errorf("site currency: %w", err)
	}
	if key.db != nil {
		currencies.put(key, cur)
	}
	return cur, nil
}

const (
	currencyLife  = time.Minute // how long a site's currency is remembered
	maxCurrencies = 4096        // remembered sites; beyond it the ones that ran out are dropped
)

// currencyKey names a site of one database: two databases may hold a site with the same id.
// Holding the *sql.DB keeps its address from being reused while the entry lives.
type currencyKey struct {
	db   *sql.DB
	site string
}

type currencyEntry struct {
	cur   string
	until time.Time
}

// currencyCache remembers SiteCurrency answers. now is the clock (tests move it).
type currencyCache struct {
	mu  sync.Mutex
	m   map[currencyKey]currencyEntry
	now func() time.Time
}

var currencies = &currencyCache{m: map[currencyKey]currencyEntry{}, now: time.Now}

func (c *currencyCache) get(k currencyKey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok || !c.now().Before(e.until) {
		return "", false
	}
	return e.cur, true
}

func (c *currencyCache) put(k currencyKey, cur string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, ok := c.m[k]; !ok && len(c.m) >= maxCurrencies {
		for old, e := range c.m {
			if !now.Before(e.until) {
				delete(c.m, old)
			}
		}
		if len(c.m) >= maxCurrencies { // all still fresh: start over instead of growing
			clear(c.m)
		}
	}
	c.m[k] = currencyEntry{cur, now.Add(currencyLife)}
}
