package query

import (
	"database/sql"
	"fmt"
	"sort"
)

type utmKey struct{ source, medium, campaign, term, content string }

// utmAny keeps the sessions the Campaigns table lists.
const utmAny = `(utm_source!='' OR utm_medium!='' OR utm_campaign!='')`

// Acquisition counts each person once per way of arriving, over all their sessions in range. The
// tables cannot give these numbers: a person who came both ways is in two rows, so adding rows
// counts them twice and subtracting the Direct row leaves them out.
func Acquisition(db DB, p Params) (AcquisitionResult, error) {
	var r AcquisitionResult
	cte, args, err := base(p)
	if err != nil {
		return r, err
	}
	if err := db.QueryRow(groupFor(db, p, cte+`SELECT count(DISTINCT CASE WHEN channel<>'Direct' THEN person END),
  count(DISTINCT CASE WHEN ai<>'' THEN person END), count(DISTINCT CASE WHEN `+utmAny+` THEN person END)
FROM (`+sessSrc+`)`), args...).Scan(&r.Referred, &r.AI, &r.Tagged); err != nil {
		return r, fmt.Errorf("acquisition: %w", err)
	}
	return r, nil
}

// Campaigns lists the UTM campaigns of landing pageviews in range, grouped by all five UTM
// tags, with visitors, sessions and bounce (traffic) and the conversion rate and revenue of
// the people whose first touch was that campaign.
func Campaigns(db DB, p Params) ([]Campaign, error) {
	rows, _, err := CampaignsPage(db, p)
	return rows, err
}

// CampaignsPage is Campaigns, p.Limit rows from p.Offset, and the number of rows on all pages.
func CampaignsPage(db DB, p Params) ([]Campaign, int, error) {
	cte, args, err := base(p)
	if err != nil {
		return nil, 0, err
	}
	const utmCols = `utm_source, utm_medium, utm_campaign, utm_term, utm_content`
	out, total := []Campaign{}, 0
	idx := map[utmKey]int{}
	err = forRows(db, groupFor(db, p, cte+sessRows()+`SELECT `+utmCols+`, count(DISTINCT person), count(*), sum(eng), count(*) OVER ()
FROM ss WHERE `+utmAny+` GROUP BY 1, 2, 3, 4, 5 ORDER BY 6 DESC, 7 DESC, 3, 1, 2, 4, 5 LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), clampLimit(p.Limit), offsetOf(p)), func(r *sql.Rows) error {
			var c Campaign
			var engaged int
			if err := r.Scan(&c.Source, &c.Medium, &c.Campaign, &c.Term, &c.Content, &c.Visitors, &c.Sessions, &engaged, &total); err != nil {
				return err
			}
			c.Bounce = bounce(c.Sessions, engaged)
			idx[utmKey{c.Source, c.Medium, c.Campaign, c.Term, c.Content}] = len(out)
			out = append(out, c)
			return nil
		})
	if err != nil {
		return nil, 0, fmt.Errorf("campaigns: %w", err)
	}
	if len(out) == 0 && offsetOf(p) > 0 { // past the last page: no row carries the total
		p.Limit, p.Offset = 1, 0
		_, total, err = CampaignsPage(db, p)
		return out, total, err
	}
	if len(out) == 0 {
		return out, 0, nil
	}
	goal, err := convGoal(db, p.Site, p.Conv)
	if err != nil {
		return nil, 0, err
	}
	cur, err := SiteCurrency(db, p.Site)
	if err != nil {
		return nil, 0, err
	}
	convExpr, gargs := "0", []any(nil)
	if goal != nil {
		var where string
		where, gargs = goalWhere(*goal)
		convExpr = "max(CASE WHEN " + where + " THEN 1 ELSE 0 END)"
		for i := range out {
			z := 0.0
			out[i].ConvRate = &z
		}
	}
	ftc, ftArgs := firstTouchCTE(p, "fc", utmCols, "f.utm_source AS utm_source, f.utm_medium AS utm_medium, "+
		"f.utm_campaign AS utm_campaign, f.utm_term AS utm_term, f.utm_content AS utm_content", "SELECT DISTINCT person FROM ev", nil)
	// As firstTouchColumns: the rate is over visitors of the range, revenue is everyone's.
	q := cte + ", " + ftc + `, pp AS (SELECT person, ` + convExpr + ` AS conv, max(type='pageview') AS visitor,
  ` + sumMinor(`CASE WHEN `+purchaseWhere+` AND `+currencyExpr+`=? THEN `+amountMinorExpr+` END`) + ` AS rev
  FROM ev GROUP BY person)
SELECT ` + utmCols + `, sum(pp.visitor), sum(pp.conv AND pp.visitor), ` + sumMinor("pp.rev") + ` FROM fc JOIN pp USING(person) GROUP BY 1, 2, 3, 4, 5`
	qargs := append(append(append(append([]any{}, args...), ftArgs...), gargs...), cur)
	err = forRows(db, q, qargs, func(r *sql.Rows) error {
		var k utmKey
		var people, conv int
		var rev int64
		if err := r.Scan(&k.source, &k.medium, &k.campaign, &k.term, &k.content, &people, &conv, &rev); err != nil {
			return err
		}
		i, ok := idx[k]
		if !ok {
			return nil
		}
		out[i].RevenueMinor = rev
		if goal != nil && people > 0 {
			rate := float64(conv) / float64(people)
			out[i].ConvRate = &rate
		}
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("campaign credit: %w", err)
	}
	return out, total, nil
}

// AIReferrals lists the AI assistants that sent visitors in range, with their most common
// landing page and the first-touch conversion rate and revenue (as the ai_source breakdown).
func AIReferrals(db DB, p Params) ([]AIReferral, error) {
	out, _, err := aiFirstTouch(db, p, true)
	return out, err
}

// aiFirstTouch is the one definition of AI referrals: the AIReferrals rows, plus each AI source's
// converting people (the numerator of its ConvRate; empty when the site has no goal). The AI
// visibility funnel's visited and converted steps read the same numbers. entries fills TopEntry.
func aiFirstTouch(db DB, p Params, entries bool) ([]AIReferral, map[string]int, error) {
	conv := map[string]int{}
	p.Offset = 0
	rows, _, err := breakdown(db, p, "ai_source", "", conv)
	if err != nil {
		return nil, nil, err
	}
	out := make([]AIReferral, 0, len(rows))
	idx := map[string]int{}
	for _, r := range rows {
		a := AIReferral{Key: r.Key, Visitors: r.Visitors, ConvRate: r.ConvRate}
		if r.Sessions != nil {
			a.Sessions = *r.Sessions
		}
		if r.RevenueMinor != nil {
			a.RevenueMinor = *r.RevenueMinor
		}
		idx[r.Key] = len(out)
		out = append(out, a)
	}
	if len(out) == 0 || !entries {
		return out, conv, nil
	}
	cte, args, err := base(p)
	if err != nil {
		return nil, nil, err
	}
	best := map[string]int{}
	err = forRows(db, groupFor(db, p, cte+sessRows()+`SELECT ai, entry, count(*) FROM ss WHERE ai!='' GROUP BY 1, 2 ORDER BY 1, 3 DESC, 2`), args,
		func(r *sql.Rows) error {
			var ai, entry string
			var n int
			if err := r.Scan(&ai, &entry, &n); err != nil {
				return err
			}
			if i, ok := idx[ai]; ok && n > best[ai] {
				best[ai], out[i].TopEntry = n, entry
			}
			return nil
		})
	if err != nil {
		return nil, nil, fmt.Errorf("ai entries: %w", err)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Visitors > out[j].Visitors })
	return out, conv, nil
}
