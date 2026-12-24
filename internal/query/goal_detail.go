package query

import (
	"database/sql"
	"fmt"
	"sort"
	"sync"
)

const (
	lowBaseVisitors = 20 // a first-touch row with fewer visitors is flagged lowBase
	maxFirstTouch   = 50 // rows in the sources and landings tables
)

// getGoal loads goal id of site, or ErrNotFound.
func getGoal(db DB, site string, id int64) (Goal, error) {
	var g Goal
	err := db.QueryRow(`SELECT id, name, kind, match FROM goals WHERE site_id=? AND id=?`, site, id).
		Scan(&g.ID, &g.Name, &g.Kind, &g.Match)
	if err == sql.ErrNoRows {
		return g, fmt.Errorf("goal %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return g, fmt.Errorf("goal %d: %w", id, err)
	}
	return g, nil
}

// goalStats counts hits, converters and the converter rate over every visitor in q's window.
func goalStats(db DB, q Params, g Goal) (GoalStats, error) {
	var s GoalStats
	cte, args, err := base(q)
	if err != nil {
		return s, err
	}
	where, wargs := goalWhere(g)
	if err := db.QueryRow(cte+`SELECT count(DISTINCT CASE WHEN type='pageview' THEN person END), coalesce(sum(`+where+`),0),
  count(DISTINCT CASE WHEN (`+where+`) AND `+pvPeople+` THEN person END) FROM ev`, append(append(args, wargs...), wargs...)...).
		Scan(&s.Base, &s.Conversions, &s.Visitors); err != nil {
		return s, fmt.Errorf("goal stats: %w", err)
	}
	if s.Base > 0 {
		s.Rate = float64(s.Visitors) / float64(s.Base)
	}
	return s, nil
}

// convHit is a converter's first hit of the goal in the window.
type convHit struct {
	person, session string
	ts              int64
	ident           bool // the person is identified (a user id)
}

// firstHits returns each converter's first hit in p's window, in hit order, and the number of
// hits. The hits are every hit (conversions); the converters are the people with a pageview in
// the window (see pvPeople).
func firstHits(db DB, p Params, g Goal) ([]convHit, int, error) {
	cte, args, err := base(p)
	if err != nil {
		return nil, 0, err
	}
	where, wargs := goalWhere(g)
	order := "ts, "
	if g.Kind == "event" {
		order = "+ts, +" // an event by name comes from events_site_name_ts, not from the whole range in order of time
	}
	out := []convHit{}
	seen := map[string]bool{}
	n := 0
	err = forRows(db, cte+`SELECT person, session_id, ts, ident, `+pvPeople+` FROM ev WHERE (`+where+`) ORDER BY `+order+`id`, append(args, wargs...), func(r *sql.Rows) error {
		var h convHit
		var visitor bool
		if err := r.Scan(&h.person, &h.session, &h.ts, &h.ident, &visitor); err != nil {
			return err
		}
		n++
		if visitor && !seen[h.person] {
			seen[h.person] = true
			out = append(out, h)
		}
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("goal hits: %w", err)
	}
	return out, n, nil
}

// GoalDetail returns one goal's numbers for the window and the comparison window, its converter
// series, first-touch sources and landing pages, and which visit converted. Unknown ids wrap ErrNotFound.
func GoalDetail(db DB, p Params, id int64) (GoalDetailResult, error) {
	res := GoalDetailResult{Series: []Point{}, PrevSeries: []Point{}, Sources: []FirstTouchRow{}, Landings: []FirstTouchRow{}}
	if err := needSite(p); err != nil {
		return res, err
	}
	g, err := getGoal(db, p.Site, id)
	if err != nil {
		return res, err
	}
	res.Goal = g
	p, _ = withoutGoalFilter(p)
	// The comparison numbers, the series and the first-touch tables are independent: run them side by
	// side on their own connections (SQLite WAL readers do not block each other).
	var prev *GoalStats
	var series, prevSeries []Point
	credited := res
	where, wargs := goalWhere(g)
	err = parallel(
		func() error {
			pp, ok := p.Prev()
			if !ok {
				return nil
			}
			st, err := goalStats(db, pp, g)
			prev = &st
			return err
		},
		func() (err error) {
			series, prevSeries, err = seriesWithPrev(p, func(q Params) ([]Point, error) {
				cte, args, err := base(q)
				if err != nil {
					return nil, err
				}
				return bucketValues(db, q, cte+`SELECT ts, person, 0 FROM ev WHERE (`+where+`) AND `+pvPeople, append(args, wargs...), true)
			})
			if err != nil {
				return fmt.Errorf("goal series: %w", err)
			}
			return nil
		},
		func() (err error) {
			credited, err = goalCredit(db, p, g, res)
			return err
		},
	)
	if err != nil {
		return res, err
	}
	credited.Prev, credited.Series, credited.PrevSeries = prev, series, prevSeries
	return credited, nil
}

// goalCredit fills the current numbers, first-touch sources and landings, and the visit split.
// It leaves Prev, Series and PrevSeries alone (GoalDetail fills them concurrently).
func goalCredit(db DB, p Params, g Goal, res GoalDetailResult) (GoalDetailResult, error) {
	var (
		hits     []convHit
		nHits    int
		persons  = []string{}
		touches  map[string][]touch
		list     []sale
		currency string
	)
	err := parallel(
		func() (err error) {
			hits, nHits, err = firstHits(db, p, g)
			return err
		},
		func() error {
			cte, args, err := base(p)
			if err != nil {
				return err
			}
			err = forRows(db, cte+`SELECT DISTINCT person FROM ev WHERE type='pageview'`, args, func(r *sql.Rows) error {
				var s string
				if err := r.Scan(&s); err != nil {
					return err
				}
				persons = append(persons, s)
				return nil
			})
			if err != nil {
				return fmt.Errorf("goal visitors: %w", err)
			}
			touches, err = sessionTouches(db, p, persons)
			return err
		},
		func() (err error) {
			if list, err = loadPurchases(db, p); err != nil {
				return err
			}
			currency, err = SiteCurrency(db, p.Site)
			return err
		},
	)
	if err != nil {
		return res, err
	}
	converters := make(map[string]bool, len(hits))
	for _, h := range hits {
		converters[h.person] = true
		if privateID(h.person, h.ident) {
			res.PrivateConverters++
		}
	}
	res.Currency = currency
	res.Cur = GoalStats{Conversions: nHits, Visitors: len(hits), Base: len(persons)}
	if len(persons) > 0 {
		res.Cur.Rate = float64(len(hits)) / float64(len(persons))
	}
	// Revenue of the converters, credited to their first touch (the same rule as RevenueBreakdown).
	credit, _, err := creditRevenue(db, p, list, currency, converters, touches)
	if err != nil {
		return res, err
	}

	first := func(person string) touch { return firstTouch(touches[person]) }
	res.Sources, res.SourcesTotal = firstTouchRows(persons, converters, first, "source", credit["source"], res.Cur.Visitors)
	res.Landings, res.LandingsTotal = firstTouchRows(persons, converters, first, "entry", credit["entry"], res.Cur.Visitors)

	for _, h := range hits {
		switch visitNumber(touches[h.person], h.session, h.ts) {
		case 1:
			res.ByVisit.First++
		case 2:
			res.ByVisit.Second++
		default:
			res.ByVisit.Later++
		}
	}
	return res, nil
}

// visitNumber is the 1-based number, over all time, of the visit at (session, ts).
func visitNumber(sessions []touch, session string, ts int64) int {
	return visitsBefore(sessions, session, ts) + 1
}

// firstTouchRows credits converters to their first-touch key for dim. visitors per key counts every
// visitor of the window with that first touch, so rate = converted / visitors of that key. It
// returns the top 50 rows and how many there are.
func firstTouchRows(persons []string, converters map[string]bool, first func(string) touch, dim string,
	credit map[string]*credited, totalConverted int) ([]FirstTouchRow, int) {
	byKey := map[string]*FirstTouchRow{}
	for _, person := range persons {
		k := first(person).key(dim)
		r := byKey[k]
		if r == nil {
			r = &FirstTouchRow{Key: k}
			byKey[k] = r
		}
		r.Visitors++
		if converters[person] {
			r.Converted++
		}
	}
	out := []FirstTouchRow{}
	for k, r := range byKey {
		if r.Converted == 0 {
			continue
		}
		r.Rate = float64(r.Converted) / float64(r.Visitors)
		r.LowBase = r.Visitors < lowBaseVisitors
		if totalConverted > 0 {
			r.Share = float64(r.Converted) / float64(totalConverted)
		}
		if c := credit[k]; c != nil {
			r.RevenueMinor = c.amount
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Converted != out[j].Converted {
			return out[i].Converted > out[j].Converted
		}
		return out[i].Key < out[j].Key
	})
	return out[:min(len(out), maxFirstTouch)], len(out)
}

// parallel runs fns concurrently (each on its own pooled connection) and returns the first error.
func parallel(fns ...func() error) error {
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = fn()
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
