package query

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// sessionAgg aggregates ev (from base) into one row per session. Run a statement that groups by session through groupFor.
const sessionAgg = `SELECT session_id, min(ts) AS start, max(` + activeEnd + `) AS end, max(` + activeEnd + `)-min(ts) AS dur,
  sum(type='pageview') AS pv, max(engaged_ms) AS em, max(type IN ('event','form','identify')) AS ce
FROM sev GROUP BY session_id HAVING pv>0`

// shortShare is the part of a site's history up to which a range is read by itself and then sorted by session. The
// planner prefers events_site_session_ts, which has the sessions in order, but only a scan of the whole history finds those of
// the range in it. Measured on 290,000 events, both cost the same at about a fifth of the history; for all
// of it the sort takes up to twice the time, and room on the disk.
const shortShare = 8

// groupFor returns q for p's range: when that is a small part of the site's history, a unary plus on the grouping
// column keeps the planner off the index.
func groupFor(db DB, p Params, q string) string {
	var first sql.NullInt64
	if err := db.QueryRow(`SELECT min(ts) FROM events WHERE site_id=?`, p.Site).Scan(&first); err != nil ||
		(p.To-p.From)*shortShare > p.now().UnixMilli()-first.Int64 {
		return q // on an error, q fails with the same one
	}
	return strings.ReplaceAll(q, "GROUP BY session_id", "GROUP BY +session_id")
}

// activeEnd is a row's last moment of activity: a pageview whose engage events were folded
// into it ends dwell_ms after it started; every other row ends at its own ts.
// It must match the events_site_end index expression (store.migrateVersioned, v3).
const activeEnd = "(ts+dwell_ms)"

// inVisit leaves out an engage row (on alias ev) of a session without a pageview, which no report counts as a visit.
// The unary plus on type is for the index on the session.
const inVisit = `(ev.type<>'engage' OR EXISTS(SELECT 1 FROM events v WHERE v.site_id=ev.site_id AND v.session_id=ev.session_id AND +v.type='pageview'))`

// engagedExpr is 1 when a sessionAgg row is an engaged session (GA4 rule).
const engagedExpr = `(pv>=2 OR em>=10000 OR ce)`

// bounce is 1 − engaged/sessions, and 0 when there are no sessions.
func bounce(sessions, engaged int) float64 {
	if sessions == 0 {
		return 0
	}
	return 1 - float64(engaged)/float64(sessions)
}

// Step is one entry in a session timeline. Engage events are folded into the
// pageview they belong to (engagedMs, scrollPct) rather than listed.
type Step struct {
	TS        int64           `json:"ts"`
	Type      string          `json:"type"`
	Path      string          `json:"path"`
	Name      string          `json:"name"`
	EngagedMs int             `json:"engagedMs"`
	ScrollPct int             `json:"scrollPct"`
	Props     json.RawMessage `json:"props"`
}

// sortSpec resolves "col" or "-col" against an allowlist of SQL expressions; "" uses def.
func sortSpec(sortKey, def string, cols map[string]string) (string, error) {
	if sortKey == "" {
		sortKey = def
	}
	dir := " ASC"
	if k, ok := strings.CutPrefix(sortKey, "-"); ok {
		sortKey, dir = k, " DESC"
	}
	col, ok := cols[sortKey]
	if !ok {
		return "", fmt.Errorf("sort %q: %w", sortKey, ErrBadSort)
	}
	return col + dir, nil
}

// ErrBadSort is returned for a sort column outside the endpoint's allowlist.
var ErrBadSort = errors.New("unknown sort")

// personLabel is how a person is shown: the identified user id, else "Visitor" and the
// last six characters of the anonymous id. The first ones are the time in ids made by the tracker,
// the same for everybody who came in the same three days.
func personLabel(person string, identified bool) string {
	if identified {
		return person
	}
	short := person
	if len(short) > 6 {
		short = short[len(short)-6:]
	}
	return "Visitor " + strings.ToUpper(short)
}

func offsetOf(p Params) int { return max(p.Offset, 0) }

var visitorSorts = map[string]string{"last": "last", "visits": "visits", "pages": "pages", "duration": "dur"}

// Visitors lists people seen in range (sort last (default, newest first), visits, pages or
// duration, "-" for descending) with p.Limit/p.Offset, and the total number of people.
// q matches the person id (user id or anon id) by case-insensitive substring. p.Search matches what
// the table shows: label, city, country, source, device, browser and system.
func Visitors(db DB, p Params, q string) ([]Person, int, error) {
	order, err := sortSpec(p.Sort, "-last", visitorSorts)
	if err != nil {
		return nil, 0, err
	}
	cte, args, err := base(p)
	if err != nil {
		return nil, 0, err
	}
	where, qargs := "", []any(nil)
	if q != "" {
		where, qargs = " WHERE instr(trail_fold(person), ?)>0", []any{strings.ToLower(q)}
	}
	// evp is ev without engage rows that belong to no pageview session, cut to the columns Visitors
	// reads (it is built once and read three times). People without a pageview are dropped by px.
	evpCols := "person, ident, ts, dwell_ms, session_id, type, country, region, city, device, browser, os"
	cte += `, evp AS (SELECT ` + evpCols + ` FROM ev WHERE (type<>'engage' OR session_id IN (SELECT session_id FROM ev WHERE type='pageview')))
`
	search, sargs := "", []any(nil)
	if p.Search != "" {
		search, sargs = searchCond(p, labelExpr("px"), "pl.city", "pl.country", "ps.source", "pl.device", "pl.browser", "pl.os")
		search = "\nWHERE " + search
	}
	// total is the people count before LIMIT: one window count, so ev is read once. A page past
	// the end returns no rows to carry it; that case counts on its own.
	sqlText := cte + `, px AS (SELECT person, max(ident) AS ident, min(ts) AS first, max(` + activeEnd + `) AS last,
    count(DISTINCT CASE WHEN session_id IN (SELECT session_id FROM ev WHERE type='pageview') THEN session_id END) AS visits,
    sum(type='pageview') AS pages FROM evp` + where + ` GROUP BY person HAVING pages>0),
  pd AS (SELECT person, sum(d) AS dur FROM (SELECT person, max(` + activeEnd + `)-min(ts) AS d FROM evp GROUP BY session_id
    HAVING sum(type='pageview')>0) GROUP BY person),
  pl AS (SELECT person, max(ts), country, region, city, device, browser, os FROM evp GROUP BY person),
  ps AS (SELECT person, min(ts), ` + sourceNameExpr + ` AS source FROM ev WHERE type='pageview' GROUP BY person)
SELECT px.person, px.ident, px.first, px.last, px.visits, px.pages, coalesce(pd.dur,0), pl.country, pl.region, pl.city,
  pl.device, pl.browser, pl.os, coalesce(ps.source,'Direct'), count(*) OVER ()
FROM px JOIN pl USING(person) LEFT JOIN pd USING(person) LEFT JOIN ps USING(person)` + search + `
ORDER BY ` + order + `, px.person LIMIT ? OFFSET ?`
	qa := append(append(append(append([]any{}, args...), qargs...), sargs...), clampLimit(p.Limit), offsetOf(p))
	out := []Person{}
	total := 0
	err = forRows(db, groupFor(db, p, sqlText), qa, func(r *sql.Rows) error {
		var v Person
		if err := r.Scan(&v.Person, &v.Identified, &v.FirstSeen, &v.LastSeen, &v.Visits, &v.Pages, &v.DurationMs,
			&v.Country, &v.Region, &v.City, &v.Device, &v.Browser, &v.OS, &v.Source, &total); err != nil {
			return err
		}
		v.Label = personLabel(v.Person, v.Identified)
		out = append(out, v)
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visitors: %w", err)
	}
	if len(out) == 0 && offsetOf(p) > 0 && p.Search != "" {
		first := p
		first.Limit, first.Offset = 1, 0
		_, total, err = Visitors(db, first, q)
		return out, total, err
	}
	if len(out) == 0 && offsetOf(p) > 0 {
		if err := db.QueryRow(cte+`SELECT count(*) FROM (SELECT person FROM evp`+where+` GROUP BY person HAVING sum(type='pageview')>0)`, append(append([]any{}, args...), qargs...)...).
			Scan(&total); err != nil {
			return nil, 0, fmt.Errorf("visitors total: %w", err)
		}
	}
	if err := addVisitsTotal(db, p.Site, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// addVisitsTotal sets VisitsAll on each person: every non-bot session ever, counted the way Journey
// lists them (same identity resolution, no range, env or filters), so a row and its journey agree.
func addVisitsTotal(db DB, site string, people []Person) error {
	if len(people) == 0 {
		return nil
	}
	ids := make([]string, len(people))
	for i, v := range people {
		ids[i] = v.Person
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("visits total: %w", err)
	}
	q := `WITH idm AS (SELECT anon_id, user_id FROM identity_map WHERE site_id=? AND rowid IN
  (SELECT min(rowid) FROM identity_map WHERE site_id=? GROUP BY anon_id)),
ids AS (SELECT value AS id FROM json_each(?)),
anons AS (SELECT id AS anon_id FROM ids UNION SELECT anon_id FROM identity_map WHERE site_id=? AND user_id IN (SELECT id FROM ids))
SELECT COALESCE(idm.user_id, e.anon_id) AS person, count(DISTINCT e.session_id)
FROM events e LEFT JOIN idm USING(anon_id)
WHERE e.site_id=? AND ` + journeyCond + ` AND e.anon_id IN (SELECT anon_id FROM anons)
GROUP BY 1`
	n := map[string]int{}
	err = forRows(db, q, []any{site, site, string(idsJSON), site, site}, func(r *sql.Rows) error {
		var person string
		var c int
		if err := r.Scan(&person, &c); err != nil {
			return err
		}
		n[person] = c
		return nil
	})
	if err != nil {
		return fmt.Errorf("visits total: %w", err)
	}
	for i := range people {
		people[i].VisitsAll = max(n[people[i].Person], people[i].Visits)
	}
	return nil
}

var sessionSorts = map[string]string{"start": "sx.start", "duration": "sx.dur", "pages": "sx.pv"}

// Sessions lists sessions in range (sort start (default, newest first), duration or pages,
// "-" for descending) with p.Limit/p.Offset, and the total. person, when set, keeps one
// person's sessions. p.Search matches the label, entry, exit, source, city and country. Goals are
// the ids of the goals hit in the session; revenue is the session's purchases in the site's
// currency.
func Sessions(db DB, p Params, person string) ([]SessionRow, int, error) {
	order, err := sortSpec(p.Sort, "-start", sessionSorts)
	if err != nil {
		return nil, 0, err
	}
	cte, args, err := base(p)
	if err != nil {
		return nil, 0, err
	}
	where, wargs := "", []any(nil)
	if person != "" {
		if person, err = personOf(db, p.Site, person); err != nil {
			return nil, 0, fmt.Errorf("sessions: %w", err)
		}
		where, wargs = " WHERE sx.person=?", []any{person}
	}
	sx := cte + `, sx AS (SELECT session_id, person, max(ident) AS ident, min(ts) AS start, max(` + activeEnd + `)-min(ts) AS dur,
  sum(type='pageview') AS pv, max(agent) AS agent FROM sev GROUP BY session_id HAVING pv>0)
`
	joins := `, sl AS (` + sessSrc + `),
  se AS (SELECT session_id, max(ts), path AS exitp FROM sev WHERE type='pageview' GROUP BY session_id)
`
	from := ` FROM sx LEFT JOIN sl USING(session_id) LEFT JOIN se USING(session_id)`
	countSQL := sx + `SELECT count(*) FROM sx`
	if p.Search != "" {
		cond, sargs := searchCond(p, labelExpr("sx"), "sl.entry", "se.exitp", "sl.source", "sl.city", "sl.country")
		if where == "" {
			where = " WHERE " + cond
		} else {
			where += " AND " + cond
		}
		wargs = append(wargs, sargs...)
		countSQL = sx + joins + `SELECT count(*)` + from
	}
	var total int
	if err := db.QueryRow(groupFor(db, p, countSQL+where), append(append([]any{}, args...), wargs...)...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("sessions total: %w", err)
	}
	sqlText := sx + joins + `SELECT sx.session_id, sx.person, sx.ident, sx.start, sx.dur, sx.pv, coalesce(sl.entry,''), coalesce(se.exitp,''),
  coalesce(sl.source,'Direct'), coalesce(sl.country,''), coalesce(sl.city,''), coalesce(sl.device,''),
  coalesce(sl.browser,''), coalesce(sl.os,''), sx.agent` + from + where + `
ORDER BY ` + order + `, sx.session_id DESC LIMIT ? OFFSET ?`
	qa := append(append(append([]any{}, args...), wargs...), clampLimit(p.Limit), offsetOf(p))
	out := []SessionRow{}
	idx := map[string]int{}
	err = forRows(db, groupFor(db, p, sqlText), qa, func(r *sql.Rows) error {
		var s SessionRow
		var ident bool
		if err := r.Scan(&s.SessionID, &s.Person, &ident, &s.Start, &s.DurationMs, &s.Pages, &s.Entry, &s.Exit,
			&s.Source, &s.Country, &s.City, &s.Device, &s.Browser, &s.OS, &s.Agent); err != nil {
			return err
		}
		s.Label, s.Goals = personLabel(s.Person, ident), []int64{}
		idx[s.SessionID] = len(out)
		out = append(out, s)
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("sessions: %w", err)
	}
	if len(out) == 0 {
		return out, total, nil
	}
	ids := make([]string, 0, len(out))
	for _, s := range out {
		ids = append(ids, s.SessionID)
	}
	idsJSON, err := json.Marshal(ids) // one argument: an export has more rows than a statement may have arguments
	if err != nil {
		return nil, 0, fmt.Errorf("sessions: %w", err)
	}
	const in = " IN (SELECT value FROM json_each(?))"
	err = forRows(db, cte+`SELECT x.session_id, g.id FROM ev x JOIN goals g ON g.site_id=?
WHERE x.session_id`+in+` AND `+goalHitCond+` GROUP BY 1, 2 ORDER BY 1, 2`,
		append(append([]any{}, args...), p.Site, string(idsJSON)), func(r *sql.Rows) error {
			var sid string
			var gid int64
			if err := r.Scan(&sid, &gid); err != nil {
				return err
			}
			out[idx[sid]].Goals = append(out[idx[sid]].Goals, gid)
			return nil
		})
	if err != nil {
		return nil, 0, fmt.Errorf("session goals: %w", err)
	}
	cur, err := SiteCurrency(db, p.Site)
	if err != nil {
		return nil, 0, err
	}
	err = forRows(db, cte+`SELECT session_id, `+sumMinor(amountMinorExpr)+` FROM ev WHERE `+purchaseWhere+` AND `+currencyExpr+`=?
  AND session_id`+in+` GROUP BY 1`, append(append([]any{}, args...), cur, string(idsJSON)), func(r *sql.Rows) error {
		var sid string
		var amt int64
		if err := r.Scan(&sid, &amt); err != nil {
			return err
		}
		out[idx[sid]].RevenueMinor = amt
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("session revenue: %w", err)
	}
	return out, total, nil
}

// goalHit reports whether a journey step hits g.
func goalHit(g Goal, s Step) bool {
	if g.Kind == "event" {
		return isEvent(s.Type, s.Name, g.Match)
	}
	if s.Type != "pageview" {
		return false
	}
	if prefix, ok := strings.CutSuffix(g.Match, "*"); ok {
		return strings.HasPrefix(s.Path, prefix)
	}
	return s.Path == g.Match
}

// personOf is the person that id stands for now: a user id, or an anon id whose visitor was
// identified since (a list on the screen or a saved link still has the anon id), else id itself.
func personOf(db DB, site, id string) (string, error) {
	person := id
	err := forRows(db, `SELECT user_id FROM identity_map WHERE site_id=?1 AND anon_id=?2
  AND NOT EXISTS (SELECT 1 FROM identity_map WHERE site_id=?1 AND user_id=?2) ORDER BY rowid LIMIT 1`,
		[]any{site, id}, func(r *sql.Rows) error { return r.Scan(&person) })
	return person, err
}

var journeyCTE = `WITH idm AS (SELECT anon_id, user_id FROM identity_map WHERE site_id=? AND rowid IN
  (SELECT min(rowid) FROM identity_map WHERE site_id=? GROUP BY anon_id)),
anons AS (SELECT anon_id FROM idm WHERE user_id=?
  UNION SELECT ? WHERE NOT EXISTS (SELECT 1 FROM idm WHERE anon_id=?))
`

// journeyAnonsSQL is the anonymous ids of a person. Working them out reads the site's identity map, so a journey
// asks once and hands the list to its two statements; each of them used to work it out again, and joined the map
// to every row without reading a column of it.
var journeyAnonsSQL = journeyCTE + `SELECT anon_id FROM anons`

// journeyAnons returns the anonymous ids of person as a JSON list for journeyFrom.
func journeyAnons(db DB, site, person string) (string, error) {
	ids := []string{}
	err := forRows(db, journeyAnonsSQL, []any{site, site, person, person, person}, func(r *sql.Rows) error {
		var id string
		if err := r.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	})
	if err != nil {
		return "", err
	}
	list, err := json.Marshal(ids)
	return string(list), err
}

// journeyFrom is the rows of the anonymous ids in a JSON list (journeyAnons).
const journeyFrom = `
FROM json_each(?) a CROSS JOIN events e INDEXED BY events_site_anon_ts
WHERE e.site_id=? AND e.anon_id=a.value AND ` + journeyCond

// journeyListSQL is a person's sessions, oldest first, each with its number of steps.
var journeyListSQL = `SELECT e.session_id, sum(e.type<>'engage'), min(e.ts), max(e.ts)` + journeyFrom + `
GROUP BY e.session_id ORDER BY min(e.ts), min(e.id)`

// journeySQL is the rows of the sessions in a JSON list.
var journeySQL = `SELECT e.session_id, e.ts, e.type, e.path, CASE WHEN e.type='identify' THEN e.user_id ELSE e.name END, e.engaged_ms, e.scroll_pct, e.props, ` + sourceNameExpr + `,
  e.country, e.city, e.device, e.agent, e.agent_via, e.dwell_ms` + journeyFrom + ` AND e.session_id IN (SELECT value FROM json_each(?))
ORDER BY e.ts, e.id`

// JourneyLimit bounds a journey. A person can be a login that many people share, or a screen in a shop that is never
// closed, with tens of thousands of steps.
type JourneyLimit struct {
	Sessions int    // the first session and the latest ones, this many together
	Steps    int    // steps of all of them together: sessions are left out until they fit
	PerVisit int    // steps of one session
	Session  string // this one too, however old
	// Within, when set, leaves what a share link may show: the sessions with at least one row inside its range, env and
	// filters, without what happened outside the range. That comes before the cut and the numbers: a link then shows the
	// latest visits it may show, and nothing tells of another one.
	Within *Params
}

// DefaultJourney is the limit for the dashboard and the API.
var DefaultJourney = JourneyLimit{Sessions: 200, Steps: 5000, PerVisit: 500}

// journeyPick returns the ids of the sessions to list, and by id: the number of the visit and how many visits before
// it are left out.
func journeyPick(db DB, site, anons string, lim JourneyLimit) (ids []string, visit, skipped map[string]int, err error) {
	type row struct {
		id    string
		steps int
	}
	all := []row{}
	var from, to int64
	err = forRows(db, journeyListSQL, []any{anons, site}, func(r *sql.Rows) error {
		var s row
		var first, last int64
		if err := r.Scan(&s.id, &s.steps, &first, &last); err != nil {
			return err
		}
		if len(all) == 0 {
			from = first
		}
		to = max(to, last)
		all = append(all, s)
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if lim.Within != nil && len(all) > 0 {
		list := make([]string, len(all))
		for i, s := range all {
			list[i] = s.id
		}
		in, err := sessionsWithin(db, *lim.Within, list, from, to)
		if err != nil {
			return nil, nil, nil, err
		}
		all = slices.DeleteFunc(all, func(s row) bool { return !in[s.id] })
	}
	keep := make([]bool, len(all))
	left, steps := lim.Sessions, lim.Steps
	take := func(i int) {
		if !keep[i] {
			keep[i] = true
			left--
			steps -= min(all[i].steps, lim.PerVisit)
		}
	}
	for i, s := range all { // the first visit says where the person came from
		if i == 0 || s.id == lim.Session {
			take(i)
		}
	}
	for i := len(all) - 1; i >= 0 && left > 0; i-- {
		if i < len(all)-1 && !keep[i] && min(all[i].steps, lim.PerVisit) > steps {
			break
		}
		take(i)
	}
	visit, skipped = map[string]int{}, map[string]int{}
	gap := 0
	for i, s := range all {
		if !keep[i] {
			gap++
			continue
		}
		ids = append(ids, s.id)
		visit[s.id], skipped[s.id] = i+1, gap
		gap = 0
	}
	return ids, visit, skipped, nil
}

// Journey returns every session of person on site (a person's or an AI agent's, never other bots), oldest first, numbered from the
// person's first visit ever. person is a user id or an anon id, resolved through identity_map
// as in base. Each session lists the goals among goals it hit (first hit of each). A very long journey is cut to
// DefaultJourney.
func Journey(db DB, site, person string, goals []Goal) ([]JourneySession, error) {
	return JourneyPart(db, site, person, goals, DefaultJourney)
}

// JourneyPart is Journey with a limit of its own.
func JourneyPart(db DB, site, person string, goals []Goal, lim JourneyLimit) ([]JourneySession, error) {
	person, err := personOf(db, site, person)
	if err != nil {
		return nil, fmt.Errorf("journey: %w", err)
	}
	out := []JourneySession{}
	anons, err := journeyAnons(db, site, person)
	if err != nil {
		return nil, fmt.Errorf("journey: %w", err)
	}
	ids, visit, skipped, err := journeyPick(db, site, anons, lim)
	if err != nil {
		return nil, fmt.Errorf("journey: %w", err)
	}
	if len(ids) == 0 {
		return out, nil
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("journey: %w", err)
	}
	bySession := map[string]int{}
	lastPV := map[string]int{} // session → index of its latest pageview step
	hit := map[string]map[int64]bool{}
	via := map[string]int{} // session → best viaRank seen
	err = forRows(db, journeySQL, []any{anons, site, string(idsJSON)}, func(r *sql.Rows) error {
		var sid, props, src, country, city, device, agent, agentVia string
		var dwell int64
		var s Step
		if err := r.Scan(&sid, &s.TS, &s.Type, &s.Path, &s.Name, &s.EngagedMs, &s.ScrollPct, &props, &src,
			&country, &city, &device, &agent, &agentVia, &dwell); err != nil {
			return err
		}
		i, ok := bySession[sid]
		if !ok {
			i = len(out)
			bySession[sid] = i
			hit[sid] = map[int64]bool{}
			out = append(out, JourneySession{SessionID: sid, Start: s.TS, Source: src, Steps: []Step{}, Goals: []GoalHit{},
				Visit: visit[sid], Skipped: skipped[sid], Country: country, City: city, Device: device})
		}
		sess := &out[i]
		sess.DurationMs = max(sess.DurationMs, s.TS+dwell-sess.Start)
		sess.Agent = max(sess.Agent, agent)
		if agent != "" {
			via[sid] = max(via[sid], viaRank[agentVia], 1)
			sess.Via = viaByRank[via[sid]]
			sess.Verified = via[sid] >= viaRank["ip"]
		}
		for _, g := range goals {
			if !hit[sid][g.ID] && goalHit(g, s) {
				hit[sid][g.ID] = true
				sess.Goals = append(sess.Goals, GoalHit{ID: g.ID, Name: g.Name, TS: s.TS})
			}
		}
		if s.Type == "engage" {
			if j, ok := lastPV[sid]; ok {
				pv := &sess.Steps[j]
				pv.EngagedMs = max(pv.EngagedMs, s.EngagedMs)
				pv.ScrollPct = max(pv.ScrollPct, s.ScrollPct)
				return nil
			}
		}
		if len(sess.Steps) >= lim.PerVisit {
			sess.MoreSteps++
			delete(lastPV, sid) // its pageview is not in the list
			return nil
		}
		s.Props = json.RawMessage(`{}`)
		if props != "" && json.Valid([]byte(props)) {
			s.Props = json.RawMessage(props)
		}
		if s.Type == "pageview" {
			lastPV[sid] = len(sess.Steps)
		}
		sess.Steps = append(sess.Steps, s)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("journey: %w", err)
	}
	if lim.Within != nil {
		insideRange(out, *lim.Within)
	}
	return out, nil
}

// sessionsWithin returns which of the sessions ids, a person's from from to to, have at least one row inside p's range,
// env and filters (the same rows base(p) keeps). Of the range only the part from from to to is read. Agents are not
// excluded: a journey is one actor's history (journeyCond), so the actor is not narrowed again here.
func sessionsWithin(db DB, p Params, ids []string, from, to int64) (map[string]bool, error) {
	p.Actor, p.From, p.To = ActorAll, max(p.From, from), min(p.To, to)
	cte, args, err := base(p)
	if err != nil {
		return nil, err
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	err = forRows(db, cte+"SELECT DISTINCT session_id FROM ev WHERE session_id IN (SELECT value FROM json_each(?))",
		append(args, string(list)), func(r *sql.Rows) error {
			var sid string
			if err := r.Scan(&sid); err != nil {
				return err
			}
			in[sid] = true
			return nil
		})
	return in, err
}

// insideRange leaves out of the sessions in js what happened outside p's range, so that nothing tells of it (Within).
func insideRange(js []JourneySession, p Params) {
	outside := func(ts int64) bool { return ts < p.From || ts > p.To }
	for i := range js {
		j := &js[i]
		end := min(j.Start+j.DurationMs, p.To)
		// The steps that a long visit leaves out are its last ones. They count only when all of them are inside.
		if len(j.Steps) > 0 && outside(j.Steps[len(j.Steps)-1].TS) || end == p.To {
			j.MoreSteps = 0
		}
		j.Steps = slices.DeleteFunc(j.Steps, func(s Step) bool { return outside(s.TS) })
		j.Goals = slices.DeleteFunc(j.Goals, func(g GoalHit) bool { return outside(g.TS) })
		if j.Start < p.From {
			j.Start = p.From
			if len(j.Steps) > 0 {
				j.Start = j.Steps[0].TS
			}
		}
		j.DurationMs = max(end-j.Start, 0)
	}
}
