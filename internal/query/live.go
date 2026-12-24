package query

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

const liveStreamCap = 50

// liveListCap is how many sources and pages Live lists. A visit spike on a large site opens thousands of pages at once, and
// the dashboard asks every 5 seconds.
const liveListCap = 50

// liveRow is the condition over ev for a row of the stream: a pageview, a click on a link to another site, or a custom event or submitted form that has a
// name. One without a name is no event on any screen and shows only in the visitor's journey.
const liveRow = `(ev.type IN ('pageview','outbound') OR ev.type IN ('event','form') AND ev.name<>'')`

// Live returns the five minutes of activity ending at p.Now: people active, pageviews and
// custom events, forms and outbound link clicks (the stream, newest first, capped at 50 with the full count), and the
// countries, landing sources and current pages of the active people (sources and pages: the top 50, with the full count).
func Live(db DB, p Params) (LiveResult, error) {
	now := p.now().UnixMilli()
	res := LiveResult{AsOf: now, Countries: []KeyCount{}, Sources: []KeyCount{}, Pages: []KeyCount{}, Stream: []LiveEvent{}}
	lp := p
	lp.Actor = "" // Live is people only, whatever actor says
	from := now - onlineWindow.Milliseconds()
	lp.From, lp.To, lp.lookback = from, now, foldLookback
	cte, args, err := base(lp)
	if err != nil {
		return res, err
	}
	// Active is what happened in the last five minutes: a row at ts, or a pageview whose folded
	// engage reaches ts+dwell_ms. ev reaches a day further back to find those pageviews.
	cte += `, ap AS MATERIALIZED (SELECT * FROM ev WHERE ` + activeEnd + `>=? AND ` + inVisit + `)
`
	args = append(args, from)
	// The landing source of each active session, read from the session's whole history.
	srcCTE := cte + `, act AS (SELECT DISTINCT session_id FROM ap),
  src AS (SELECT session_id, min(ts), ` + sourceNameExpr + ` AS source FROM events
    WHERE site_id=? AND type='pageview' AND session_id IN (SELECT session_id FROM act) GROUP BY session_id)
`
	sargs := append(append([]any{}, args...), p.Site)
	if err := db.QueryRow(cte+`SELECT (SELECT count(DISTINCT person) FROM ap), coalesce(sum(type<>'engage' AND ts>=?),0),
  coalesce(sum(`+liveRow+` AND ts>=?),0) FROM ev`, append(append([]any{}, args...), from, from)...).
		Scan(&res.Active, &res.Events5m, &res.StreamTotal); err != nil {
		return res, fmt.Errorf("live totals: %w", err)
	}
	err = forRows(db, srcCTE+`SELECT ev.ts, ev.person, ev.ident, ev.session_id, ev.type, ev.path, ev.name, ev.country, ev.city,
  coalesce(src.source,'Direct')
FROM ev LEFT JOIN src USING(session_id) WHERE `+liveRow+` AND ev.ts>=? ORDER BY ev.ts DESC, ev.id DESC LIMIT ?`,
		append(sargs, from, liveStreamCap), func(r *sql.Rows) error {
			var e LiveEvent
			var ident bool
			if err := r.Scan(&e.TS, &e.Person, &ident, &e.SessionID, &e.Type, &e.Path, &e.Name, &e.Country, &e.City, &e.Source); err != nil {
				return err
			}
			e.Label = personLabel(e.Person, ident)
			if e.Type == "outbound" {
				e.Name = outboundName // stored without a name; the Events list calls it this too
			}
			res.Stream = append(res.Stream, e)
			return nil
		})
	if err != nil {
		return res, fmt.Errorf("live stream: %w", err)
	}
	// Each active person's latest event gives their country, source and current page.
	countries, sources, pages := map[string]int{}, map[string]int{}, map[string]int{}
	err = forRows(db, srcCTE+`, last AS (SELECT person, max(`+activeEnd+`), session_id, country FROM ap GROUP BY person),
  lastpv AS (SELECT person, max(ts), path FROM ev WHERE type='pageview' AND person IN (SELECT person FROM ap) GROUP BY person)
SELECT last.country, coalesce(src.source,'Direct'), coalesce(lastpv.path,'')
FROM last LEFT JOIN src USING(session_id) LEFT JOIN lastpv USING(person)`, sargs, func(r *sql.Rows) error {
		var c, s, pg string
		if err := r.Scan(&c, &s, &pg); err != nil {
			return err
		}
		if c != "" {
			countries[c]++
		}
		sources[s]++
		if pg != "" {
			pages[pg]++
		}
		return nil
	})
	if err != nil {
		return res, fmt.Errorf("live tallies: %w", err)
	}
	res.Countries, res.Sources, res.Pages = tally(countries), tally(sources), tally(pages)
	res.SourcesTotal, res.PagesTotal = len(res.Sources), len(res.Pages)
	res.Sources, res.Pages = res.Sources[:min(len(res.Sources), liveListCap)], res.Pages[:min(len(res.Pages), liveListCap)]
	return res, nil
}

// tally sorts counts by count, then key.
func tally(m map[string]int) []KeyCount {
	out := make([]KeyCount, 0, len(m))
	for k, n := range m {
		out = append(out, KeyCount{Key: k, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.Compare(out[i].Key, out[j].Key) < 0
	})
	return out
}
