package query

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
)

const maxPurchases = 100 // latest purchases listed on the Revenue screen

// revenueDims are the first-touch dimensions revenue can be credited to.
var revenueDims = map[string]bool{"source": true, "channel": true, "campaign": true, "entry": true, "country": true, "device": true}

// touch is one session's landing pageview: when the visit started and where it came from.
type touch struct {
	session, source, channel, campaign, entry, country, device string
	start                                                      int64
	hidden                                                     bool // in a share link: a visit the link does not show
}

// outsideLink stands for the landing page of a first touch that a share link does not show. The
// touch still names its source, channel, campaign, country and device, so that a shared report
// credits the same sources as the dashboard.
const outsideLink = "(outside this link)"

// key is the touch's value for a first-touch dim; empty values read "(none)".
func (t touch) key(dim string) string {
	var v string
	switch dim {
	case "source":
		v = t.source
	case "channel":
		v = t.channel
	case "campaign":
		v = t.campaign
	case "entry":
		v = t.entry
	case "country":
		v = t.country
	case "device":
		v = t.device
	}
	if v == "" {
		return "(none)"
	}
	return v
}

// sessionTouches returns every session ever (same env, no bots) of the listed persons, oldest first.
// Source and channel are named only on each person's first session (the first touch; the rule CASE is
// costly), later sessions carry them empty. Only the persons' own anon ids are scanned (events_site_anon_ts).
func sessionTouches(db DB, p Params, persons []string) (map[string][]touch, error) {
	out := map[string][]touch{}
	if len(persons) == 0 {
		return out, nil
	}
	who, err := json.Marshal(persons)
	if err != nil {
		return nil, err
	}
	q := `WITH idm AS (SELECT anon_id, user_id FROM identity_map WHERE site_id=? AND rowid IN
  (SELECT min(rowid) FROM identity_map WHERE site_id=? GROUP BY anon_id)),
who(person) AS (SELECT value FROM json_each(?)),
anons(anon_id) AS (SELECT person FROM who UNION SELECT anon_id FROM idm WHERE user_id IN (SELECT person FROM who)),
sess AS (SELECT COALESCE(idm.user_id, e.anon_id) AS person, e.session_id, min(e.ts) AS ts, e.referrer_host,
    e.utm_source, e.utm_medium, e.utm_campaign, e.path, e.country, e.device
  FROM events e LEFT JOIN idm USING(anon_id)
  WHERE e.site_id=? AND ` + actorCond(p, "e") + ` AND e.type='pageview' AND e.anon_id IN (SELECT anon_id FROM anons)`
	args := []any{p.Site, p.Site, string(who), p.Site}
	if p.Env != "" && p.Env != "all" {
		q += " AND e.env=?"
		args = append(args, p.Env)
	}
	// min(ts) with bare columns: SQLite takes the other columns from the session's first pageview.
	q += ` GROUP BY e.session_id)
SELECT person, session_id, ts, CASE WHEN pn=1 THEN ` + sourceNameExpr + ` ELSE '' END,
  CASE WHEN pn=1 THEN ` + channelExpr + ` ELSE '' END, utm_campaign, path, country, device FROM (
  SELECT *, row_number() OVER (PARTITION BY person ORDER BY ts, session_id) AS pn FROM sess
  WHERE person IN (SELECT person FROM who))
ORDER BY person, ts, session_id`
	err = forRows(db, q, args, func(r *sql.Rows) error {
		var person string
		var t touch
		if err := r.Scan(&person, &t.session, &t.start, &t.source, &t.channel, &t.campaign, &t.entry, &t.country, &t.device); err != nil {
			return err
		}
		out[person] = append(out[person], t)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("session touches: %w", err)
	}
	if p.Shared {
		err = hideOutside(db, p, out)
	}
	return out, err
}

// hideOutside marks the touches a share link does not show, by the rule of JourneyLimit.Within: the visit
// has no row inside p's range and filters. A landing page opened before the range has no name, also
// when its visit goes on into the range.
func hideOutside(db DB, p Params, touches map[string][]touch) error {
	cte, args, err := base(p)
	if err != nil {
		return err
	}
	shown := map[string]bool{}
	err = forRows(db, cte+`SELECT DISTINCT session_id FROM ev`, args, func(r *sql.Rows) error {
		var sid string
		if err := r.Scan(&sid); err != nil {
			return err
		}
		shown[sid] = true
		return nil
	})
	if err != nil {
		return fmt.Errorf("sessions of the link: %w", err)
	}
	for _, list := range touches {
		for i := range list {
			t := &list[i]
			t.hidden = !shown[t.session]
			if t.hidden || t.start < p.From {
				t.entry = outsideLink
			}
		}
	}
	return nil
}

// firstTouch is a person's first session ever, given their sessions oldest first; none reads Direct.
func firstTouch(sessions []touch) touch {
	if len(sessions) > 0 {
		return sessions[0]
	}
	return touch{source: "Direct", channel: "Direct"}
}

// sale is one Purchase event in range. A negative amount is a refund: it lowers the net revenue, and is
// no purchase, no buyer and no part of the average order.
type sale struct {
	ts, amount            int64
	person, session, plan string
	currency              string
	identified            bool
}

func (b sale) refund() bool { return b.amount < 0 }

// loadPurchases returns the purchases in p's window (every currency), newest first.
func loadPurchases(db DB, p Params) ([]sale, error) {
	cte, args, err := base(p)
	if err != nil {
		return nil, err
	}
	out := []sale{}
	err = forRows(db, cte+`SELECT ts, person, ident, session_id, `+amountMinorExpr+`, `+currencyExpr+`,
  coalesce(CAST(json_extract(`+propsObj+`,'$.plan') AS TEXT),'')
FROM ev WHERE `+purchaseWhere+` ORDER BY ts DESC, id DESC`, args, func(r *sql.Rows) error {
		var b sale
		if err := r.Scan(&b.ts, &b.person, &b.identified, &b.session, &b.amount, &b.currency, &b.plan); err != nil {
			return err
		}
		out = append(out, b)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("purchases: %w", err)
	}
	return out, nil
}

// money sums purchases in currency; other counts the purchases in any other currency.
func money(list []sale, currency string) (m Money, other int) {
	buyers := map[string]bool{}
	var gross int64
	for _, b := range list {
		if b.currency != currency {
			if !b.refund() {
				other++
			}
			continue
		}
		m.NetMinor += b.amount
		if b.refund() {
			m.Refunds++
			continue
		}
		gross += b.amount
		m.Purchases++
		buyers[b.person] = true
	}
	m.Buyers = len(buyers)
	if m.Purchases > 0 {
		m.AovMinor = (gross + int64(m.Purchases)/2) / int64(m.Purchases) // rounded; gross is never negative
	}
	return m, other
}

// countSales sets N, the number of purchases in currency, on every bucket that has begun. The list of
// purchases a client gets is capped, so it cannot count them itself.
func countSales(pts []Point, list []sale, currency string) {
	ns := make([]int, len(pts))
	for _, b := range list {
		if b.currency != currency || b.refund() {
			continue
		}
		if i := sort.Search(len(pts), func(i int) bool { return pts[i].T > b.ts }) - 1; i >= 0 {
			ns[i]++
		}
	}
	for i := range pts {
		if pts[i].V != nil {
			pts[i].N = &ns[i]
		}
	}
}

// Revenue returns the window's revenue as reported by the site's Purchase events, in the site's currency
// (SiteCurrency; purchases in any other currency are counted in OtherCurrencyPurchases and left out):
// totals for the window and the comparison window, the series and the 100 latest purchases and refunds.
func Revenue(db DB, p Params) (RevenueResult, error) {
	res := RevenueResult{Currency: "USD", Series: []Point{}, PrevSeries: []Point{}, Purchases: []Purchase{}}
	if p.Site == "" {
		return res, nil // no site, nothing to report
	}
	if err := needSite(p); err != nil {
		return res, err
	}
	list, err := loadPurchases(db, p)
	if err != nil {
		return res, err
	}
	if res.Currency, err = SiteCurrency(db, p.Site); err != nil {
		return res, err
	}
	res.Cur, res.OtherCurrencyPurchases = money(list, res.Currency)
	for _, b := range list {
		if b.currency == res.Currency && !b.refund() && privateID(b.person, b.identified) {
			res.PrivatePurchases++
		}
	}
	var prevList []sale
	if pp, ok := p.Prev(); ok {
		if prevList, err = loadPurchases(db, pp); err != nil {
			return res, err
		}
		m, _ := money(prevList, res.Currency)
		res.Prev = &m
	}
	res.Series, res.PrevSeries, err = seriesWithPrev(p, func(q Params) ([]Point, error) {
		cte, args, err := base(q)
		if err != nil {
			return nil, err
		}
		return bucketValues(db, q, cte+`SELECT ts, '', `+amountMinorExpr+` FROM ev WHERE `+purchaseWhere+
			` AND `+currencyExpr+`=?`, append(args, res.Currency), false)
	})
	if err != nil {
		return res, fmt.Errorf("revenue series: %w", err)
	}
	countSales(res.Series, list, res.Currency)
	countSales(res.PrevSeries, prevList, res.Currency)

	latest := make([]sale, 0, maxPurchases)
	persons := []string{}
	seen := map[string]bool{}
	for _, b := range list {
		if b.currency != res.Currency {
			continue
		}
		latest = append(latest, b)
		if !seen[b.person] {
			seen[b.person] = true
			persons = append(persons, b.person)
		}
		if len(latest) == maxPurchases {
			break
		}
	}
	touches, err := sessionTouches(db, p, persons)
	if err != nil {
		return res, err
	}
	for _, b := range latest {
		res.Purchases = append(res.Purchases, Purchase{
			TS: b.ts, Person: b.person, Label: personLabel(b.person, b.identified), SessionID: b.session,
			AmountMinor: b.amount, Plan: b.plan, VisitsBefore: visitsBefore(touches[b.person], b.session, b.ts),
		})
	}
	return res, nil
}

// visitsBefore counts the person's visits that began before the visit of the event at (session, ts).
// sessions are the person's visits, the sessions with a pageview.
//
// A session that is not among them has no pageview. That is an event sent from a page that stayed
// open past the 30 minute idle limit (someone filling in a long form: the tracker sends nothing
// while they type), which carries a new session id. It is not a visit on any screen, so the event
// belongs to the last visit that began before it, and that visit is not one "before".
func visitsBefore(sessions []touch, session string, ts int64) int {
	start, found := ts, false
	for _, s := range sessions {
		if s.session == session {
			start, found = s.start, true
		}
	}
	n := 0
	for _, s := range sessions {
		if s.session != session && s.start < start && !s.hidden {
			n++
		}
	}
	if !found && n > 0 {
		n-- // the newest of them is the event's own visit
	}
	return n
}

// RevenueBreakdown credits the window's revenue (site currency) to each buyer's first touch by dim:
// source, channel, campaign, entry, country or device.
func RevenueBreakdown(db DB, p Params, dim string) ([]RevenueRow, error) {
	if !revenueDims[dim] {
		return nil, fmt.Errorf("revenue dim %q: %w", dim, ErrBadDim)
	}
	if err := needSite(p); err != nil {
		return nil, err
	}
	list, err := loadPurchases(db, p)
	if err != nil {
		return nil, err
	}
	currency, err := SiteCurrency(db, p.Site)
	if err != nil {
		return nil, err
	}
	credit, total, err := creditRevenue(db, p, list, currency, nil, nil)
	if err != nil {
		return nil, err
	}
	rows := []RevenueRow{}
	for key, c := range credit[dim] {
		r := RevenueRow{Key: key, RevenueMinor: c.amount, Purchases: c.purchases, Buyers: len(c.buyers)}
		if total > 0 {
			r.Share = float64(c.amount) / float64(total)
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].RevenueMinor != rows[j].RevenueMinor {
			return rows[i].RevenueMinor > rows[j].RevenueMinor
		}
		return rows[i].Key < rows[j].Key
	})
	if most := max(p.Limit, 1000); len(rows) > most { // more only for an export
		rows = rows[:most]
	}
	return rows, nil
}

type credited struct {
	amount    int64
	purchases int
	buyers    map[string]bool
}

// creditRevenue credits purchases in currency to their buyer's first touch, per dim and key.
// only, when set, restricts the buyers; known, when set, already holds the buyers' sessions. total is the credited net.
func creditRevenue(db DB, p Params, list []sale, currency string, only map[string]bool,
	known map[string][]touch) (map[string]map[string]*credited, int64, error) {
	persons := []string{}
	seen := map[string]bool{}
	for _, b := range list {
		if b.currency == currency && !seen[b.person] && (only == nil || only[b.person]) {
			seen[b.person] = true
			persons = append(persons, b.person)
		}
	}
	if known == nil {
		var err error
		if known, err = sessionTouches(db, p, persons); err != nil {
			return nil, 0, err
		}
	}
	out := map[string]map[string]*credited{}
	var total int64
	for dim := range revenueDims {
		out[dim] = map[string]*credited{}
	}
	for _, b := range list {
		if b.currency != currency || !seen[b.person] {
			continue
		}
		total += b.amount
		t := firstTouch(known[b.person])
		for dim := range revenueDims {
			k := t.key(dim)
			c := out[dim][k]
			if c == nil {
				c = &credited{buyers: map[string]bool{}}
				out[dim][k] = c
			}
			c.amount += b.amount
			if !b.refund() {
				c.purchases++
				c.buyers[b.person] = true
			}
		}
	}
	return out, total, nil
}
