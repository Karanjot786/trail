package query

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// sourceRule names a referrer. Host matches the bare referrer host or any subdomain of it;
// a Host ending in "." matches that name under any country's ending (google.co.in, www.google.de, …),
// and the subdomains in Subs (separated by spaces) of it, but no other: accounts.google.com is a sign-in and
// mail.google.com a mail, not a search.
// UTM, when set, also matches a direct visit with one of these utm_source values (separated by spaces).
// Provider names the company behind an AI source (the same names as the crawler catalogue).
type sourceRule struct {
	Host, Subs, UTM, Name, Channel, Provider string
}

// aiProvider is the company behind AI source name; an unknown source names itself.
func aiProvider(name string) string {
	for _, r := range sourceRules {
		if r.Channel == "AI" && r.Name == name && r.Provider != "" {
			return r.Provider
		}
	}
	return name
}

// sourceRules is the compile-time list behind sourceNameExpr, channelExpr and aiSourceExpr.
// AI rules come first so gemini.google.com is not read as Google search.
var sourceRules = []sourceRule{
	{Host: "chatgpt.com", UTM: "chatgpt.com", Name: "ChatGPT", Channel: "AI", Provider: "OpenAI"},
	{Host: "chat.openai.com", Name: "ChatGPT", Channel: "AI", Provider: "OpenAI"},
	{Host: "perplexity.ai", UTM: "perplexity perplexity.ai", Name: "Perplexity", Channel: "AI", Provider: "Perplexity"},
	{Host: "claude.ai", UTM: "claude.ai", Name: "Claude", Channel: "AI", Provider: "Anthropic"},
	{Host: "gemini.google.com", Name: "Gemini", Channel: "AI", Provider: "Google"},
	{Host: "copilot.microsoft.com", UTM: "copilot.com", Name: "Copilot", Channel: "AI", Provider: "Microsoft"},
	{Host: "chat.deepseek.com", Name: "DeepSeek", Channel: "AI", Provider: "DeepSeek"},
	{Host: "grok.com", Name: "Grok", Channel: "AI", Provider: "xAI"},
	{Host: "meta.ai", Name: "Meta AI", Channel: "AI", Provider: "Meta"},
	{Host: "chat.mistral.ai", Name: "Le Chat", Channel: "AI", Provider: "Mistral"},
	{Host: "you.com", Name: "You.com", Channel: "AI", Provider: "You.com"},
	{Host: "phind.com", Name: "Phind", Channel: "AI", Provider: "Phind"},

	{Host: "google.", Subs: "images lens cse scholar", Name: "Google", Channel: "Organic search"},
	{Host: "com.google.android.googlequicksearchbox", Name: "Google", Channel: "Organic search"}, // the Google app
	{Host: "bing.com", Name: "Bing", Channel: "Organic search"},
	{Host: "duckduckgo.com", Name: "DuckDuckGo", Channel: "Organic search"},
	{Host: "search.brave.com", Name: "Brave Search", Channel: "Organic search"},
	{Host: "search.yahoo.com", Name: "Yahoo", Channel: "Organic search"},
	{Host: "search.yahoo.co.jp", Name: "Yahoo", Channel: "Organic search"},
	{Host: "yandex.", Subs: "m images", Name: "Yandex", Channel: "Organic search"},
	{Host: "ru.yandex.searchplugin", Name: "Yandex", Channel: "Organic search"}, // the Yandex app
	{Host: "baidu.com", Name: "Baidu", Channel: "Organic search"},
	{Host: "ecosia.org", Name: "Ecosia", Channel: "Organic search"},
	{Host: "kagi.com", Name: "Kagi", Channel: "Organic search"},
	{Host: "startpage.com", Name: "Startpage", Channel: "Organic search"},
	{Host: "qwant.com", Name: "Qwant", Channel: "Organic search"},

	{Host: "t.co", Name: "X", Channel: "Social"},
	{Host: "x.com", Name: "X", Channel: "Social"},
	{Host: "twitter.com", Name: "X", Channel: "Social"},
	{Host: "news.ycombinator.com", Name: "Hacker News", Channel: "Social"},
	{Host: "reddit.com", Name: "Reddit", Channel: "Social"},
	{Host: "linkedin.com", Name: "LinkedIn", Channel: "Social"},
	{Host: "lnkd.in", Name: "LinkedIn", Channel: "Social"},
	{Host: "facebook.com", Name: "Facebook", Channel: "Social"},
	{Host: "instagram.com", Name: "Instagram", Channel: "Social"},
	{Host: "youtube.com", Name: "YouTube", Channel: "Social"},
	{Host: "bsky.app", Name: "Bluesky", Channel: "Social"},
	{Host: "threads.net", Name: "Threads", Channel: "Social"},

	{Host: "github.com", Name: "GitHub", Channel: "Referral"},
}

// Generated once from sourceRules (constants only, quotes doubled): never from user input.
// They read the columns referrer_host, utm_source, utm_medium and utm_campaign of one event,
// which for source purposes is a session's landing pageview.
var (
	sourceNameExpr = buildSourceName()
	channelExpr    = buildChannel()
	aiSourceExpr   = buildAISource()
)

func sqlStr(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// ruleMatch is the SQL condition for one rule.
func ruleMatch(r sourceRule) string {
	starts := func(p string) string {
		return "substr(referrer_host,1," + strconv.Itoa(len(p)) + ")=" + sqlStr(p)
	}
	var c string
	if strings.HasSuffix(r.Host, ".") {
		any := []string{starts(r.Host)}
		for _, sub := range strings.Fields("www " + r.Subs) {
			any = append(any, starts(sub+"."+r.Host))
		}
		c = "(" + strings.Join(any, " OR ") + ")"
	} else {
		c = "(referrer_host=" + sqlStr(r.Host) + " OR substr(referrer_host,-" + strconv.Itoa(len(r.Host)+1) + ")=" + sqlStr("."+r.Host) + ")"
	}
	if utm := strings.Fields(r.UTM); len(utm) > 0 {
		for i, u := range utm {
			utm[i] = sqlStr(u)
		}
		// utm_source!='' first: most visits carry no tag, and lower() would run once per rule for each of them.
		c = "(" + c + " OR (referrer_host='' AND utm_source!='' AND lower(utm_source) IN (" + strings.Join(utm, ",") + ")))"
	}
	return c
}

func sourceNames() []string {
	out := make([]string, 0, len(sourceRules))
	for _, r := range sourceRules {
		out = append(out, r.Name)
	}
	return out
}

// buildSourceName names a session's source. A utm_source is typed by hand, so its case says nothing:
// "google" and "Google" are the source that the referrer names Google, and "Newsletter" is
// "newsletter". The utm_source dimension and the campaigns keep the tag as it was sent.
func buildSourceName() string {
	var b strings.Builder
	b.WriteString("(CASE")
	for _, r := range sourceRules {
		b.WriteString(" WHEN " + ruleMatch(r) + " THEN " + sqlStr(r.Name))
	}
	b.WriteString(" WHEN referrer_host!='' THEN referrer_host WHEN utm_source!='' THEN CASE lower(utm_source)")
	seen := map[string]bool{}
	for _, name := range append(sourceNames(), "Direct") {
		if k := strings.ToLower(name); !seen[k] {
			seen[k] = true
			b.WriteString(" WHEN " + sqlStr(k) + " THEN " + sqlStr(name))
		}
	}
	b.WriteString(" ELSE lower(utm_source) END ELSE 'Direct' END)")
	return b.String()
}

func buildChannel() string {
	var b strings.Builder
	b.WriteString("(CASE")
	for _, r := range sourceRules {
		if r.Channel == "AI" {
			b.WriteString(" WHEN " + ruleMatch(r) + " THEN 'AI'")
		}
	}
	b.WriteString(" WHEN lower(utm_medium) IN ('email','newsletter') THEN 'Email'")
	b.WriteString(" WHEN lower(utm_medium) IN ('cpc','ppc') OR substr(lower(utm_medium),1,4)='paid' THEN 'Paid'")
	for _, ch := range []string{"Organic search", "Social", "Referral"} {
		for _, r := range sourceRules {
			if r.Channel == ch {
				b.WriteString(" WHEN " + ruleMatch(r) + " THEN " + sqlStr(ch))
			}
		}
	}
	b.WriteString(" WHEN utm_source!='' OR utm_medium!='' OR utm_campaign!='' THEN 'Campaign'")
	b.WriteString(" WHEN referrer_host!='' THEN 'Referral' ELSE 'Direct' END)")
	return b.String()
}

func buildAISource() string {
	var b strings.Builder
	b.WriteString("(CASE")
	for _, r := range sourceRules {
		if r.Channel == "AI" {
			b.WriteString(" WHEN " + ruleMatch(r) + " THEN " + sqlStr(r.Name))
		}
	}
	b.WriteString(" ELSE '' END)")
	return b.String()
}

// ftCols maps the dims that carry first-touch conversion and revenue columns to the ft column.
var ftCols = map[string]string{
	"source": "source", "channel": "channel", "ai_source": "CASE WHEN channel='AI' THEN source ELSE '' END",
	"utm_campaign": "campaign", "entry": "entry", "country": "country", "device": "device",
}

// sessCols maps each session dim to its sessSrc column (compile-time constants).
var sessCols = map[string]string{
	"referrer": "referrer_host", "source": "source", "channel": "channel", "ai_source": "ai", "entry": "entry",
	"utm_source": "utm_source", "utm_medium": "utm_medium", "utm_campaign": "utm_campaign",
	"utm_term": "utm_term", "utm_content": "utm_content",
}

// sessRows is one row per session with a pageview: sessSrc's landing columns plus the session
// aggregates (pv, dur) and eng (1 when engaged). It follows base()'s CTE.
func sessRows() string {
	return `, ss AS (SELECT s.*, a.pv AS pv, a.dur AS dur, ` + engagedExpr + ` AS eng
  FROM (` + sessSrc + `) s JOIN (` + sessionAgg + `) a USING(session_id))
`
}

// Breakdown returns the top values of dim by visitors (exit: by exits). q filters keys by
// case-insensitive substring. Rows carry sessions and bounce; the dims in ftCols also carry
// the conversion rate and revenue credited by first touch; entry adds entries and the top
// source, exit adds exits, views and exit rate, city adds country and region.
func Breakdown(db DB, p Params, dim, q string, limit int) ([]Row, error) {
	p.Limit, p.Offset = limit, 0
	rows, _, err := breakdown(db, p, dim, q, nil)
	return rows, err
}

// BreakdownPage is Breakdown for one page, p.Limit rows from p.Offset, and the number of rows on
// all pages.
func BreakdownPage(db DB, p Params, dim, q string) ([]Row, int, error) {
	return breakdown(db, p, dim, q, nil)
}

// breakdown is BreakdownPage; conv, when not nil, receives each first-touch key's converting people
// (the numerator of its ConvRate).
func breakdown(db DB, p Params, dim, q string, conv map[string]int) ([]Row, int, error) {
	d, ok := dims[dim]
	if !ok {
		return nil, 0, fmt.Errorf("dim %q: %w", dim, ErrBadDim)
	}
	cte, args, err := base(p)
	if err != nil {
		return nil, 0, err
	}
	search := ""
	var tail []any
	if q != "" {
		search = " AND instr(trail_fold(k), ?)>0"
		tail = append(tail, strings.ToLower(q))
	}
	tail = append(tail, clampLimit(p.Limit), offsetOf(p))
	order := ` GROUP BY k ORDER BY 2 DESC, 3 DESC, 4 DESC, 1 LIMIT ? OFFSET ?`

	// Every query yields k, visitors, pageviews, total, sessions, engaged, country, region and the
	// number of rows on all pages.
	var sqlText string
	switch d.kind {
	case dimRow, dimClock:
		// Only pageviews, as in totals: somebody who merely sent an event from a page did not view it.
		expr := d.expr
		if d.kind == dimClock {
			expr = "CAST(" + p.clockExpr(d, "e.ts") + " AS TEXT)"
		}
		sqlText = cte + `SELECT k, count(DISTINCT person), sum(type='pageview'), count(*), count(DISTINCT session_id),
  count(DISTINCT CASE WHEN eng THEN session_id END), max(country), max(region), count(*) OVER ()
FROM (SELECT ` + expr + ` AS k, e.person, e.type, e.session_id, e.country, e.region, ` + engagedExpr + ` AS eng
  FROM ev e JOIN (` + sessionAgg + `) a USING(session_id))
WHERE k!='' AND type='pageview'` + search + order
	case dimSession:
		sqlText = cte + sessRows() + `SELECT k, count(DISTINCT person), sum(pv), 0, count(*), sum(eng), '', '', count(*) OVER ()
FROM (SELECT ` + sessCols[dim] + ` AS k, person, pv, eng FROM ss) WHERE k!=''` + search + order
	case dimExit:
		rows, total, err := exitRows(db, p, cte, args, search, tail)
		if err == nil && len(rows) == 0 && offsetOf(p) > 0 {
			total, err = totalOf(db, p, dim, q)
		}
		return rows, total, err
	case dimEvent:
		sqlText = cte + `SELECT k, count(DISTINCT person), 0, count(*), count(DISTINCT session_id), 0, '', '', count(*) OVER ()
FROM (SELECT CASE WHEN type='outbound' THEN '` + outboundKey + `' ELSE name END AS k, person, session_id
  FROM ev WHERE type<>'pageview' AND type IN ('outbound','event','form') AND (type='outbound' OR name!=''))
WHERE k!=''` + search + order
	case dimGoal:
		args = append(args, p.Site)
		// Visitors are the converters, total the conversions (see pvPeople).
		sqlText = cte + `SELECT k, count(DISTINCT CASE WHEN visitor THEN person END), 0, count(*), count(DISTINCT session_id), 0, '', '', count(*) OVER ()
FROM (SELECT g.name AS k, x.person, x.session_id, x.person IN (SELECT person FROM ev WHERE type='pageview') AS visitor
  FROM ev x JOIN goals g ON g.site_id=? WHERE ` + goalHitCond + `)
WHERE k!=''` + search + order
	}
	rows, total := []Row{}, 0
	err = forRows(db, groupFor(db, p, sqlText), append(args, tail...), func(r *sql.Rows) error {
		var row Row
		var sessions, engaged int
		if err := r.Scan(&row.Key, &row.Visitors, &row.Pageviews, &row.Total, &sessions, &engaged, &row.Country, &row.Region, &total); err != nil {
			return err
		}
		if d.kind != dimEvent && d.kind != dimGoal {
			row.Total = 0
			b := bounce(sessions, engaged)
			row.Sessions, row.Bounce = &sessions, &b
		}
		if dim != "city" {
			row.Country, row.Region = "", ""
		}
		if dim == "entry" {
			row.Entries = row.Sessions
		}
		rows = append(rows, row)
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("breakdown %s: %w", dim, err)
	}
	if len(rows) == 0 && offsetOf(p) > 0 {
		total, err = totalOf(db, p, dim, q)
		return rows, total, err
	}
	if dim == "entry" {
		if err := entryTopSources(db, p, cte, args, rows); err != nil {
			return nil, 0, err
		}
	}
	if col, ok := ftCols[dim]; ok && len(rows) > 0 {
		if err := firstTouchColumns(db, p, cte, args, col, rows, conv); err != nil {
			return nil, 0, err
		}
	}
	return rows, total, nil
}

// totalOf is the number of rows for a page past the last one, which has no row to carry it.
func totalOf(db DB, p Params, dim, q string) (int, error) {
	p.Limit, p.Offset = 1, 0
	_, total, err := breakdown(db, p, dim, q, nil)
	return total, err
}

// exitRows lists the last pageview paths of sessions with exits, views and exit rate. It reads
// sev, whole sessions, as the entry pages and the Sessions list do: under a page filter ev holds
// only the filtered page's rows, so every session that viewed the page would end on it. The rows
// are then the pages where those sessions left, each with its views in those sessions.
func exitRows(db DB, p Params, cte string, args []any, search string, tail []any) ([]Row, int, error) {
	sqlText := cte + `SELECT k, v.visitors, v.views, x.exits, count(*) OVER () FROM
  (SELECT exitp AS k, count(*) AS exits FROM (SELECT session_id, max(ts), path AS exitp FROM sev WHERE type='pageview' GROUP BY session_id) GROUP BY exitp) x
  JOIN (SELECT path, count(DISTINCT person) AS visitors, count(*) AS views FROM sev WHERE type='pageview' GROUP BY path) v ON v.path=x.k
WHERE k!=''` + search + ` ORDER BY 4 DESC, 2 DESC, 1 LIMIT ? OFFSET ?`
	rows, total := []Row{}, 0
	err := forRows(db, groupFor(db, p, sqlText), append(args, tail...), func(r *sql.Rows) error {
		var row Row
		var exits, views int
		if err := r.Scan(&row.Key, &row.Visitors, &views, &exits, &total); err != nil {
			return err
		}
		rate := 0.0
		if views > 0 {
			rate = float64(exits) / float64(views)
		}
		row.Pageviews, row.Exits, row.Views, row.ExitRate = views, &exits, &views, &rate
		rows = append(rows, row)
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("breakdown exit: %w", err)
	}
	return rows, total, nil
}

// entryTopSources sets each entry row's top landing source: the one that brought the most people,
// as the row's visitors are counted (ties: by name).
func entryTopSources(db DB, p Params, cte string, args []any, rows []Row) error {
	idx := map[string]int{}
	for i, r := range rows {
		idx[r.Key] = i
	}
	best := map[string]int{}
	err := forRows(db, groupFor(db, p, cte+sessRows()+`SELECT entry, source, count(DISTINCT person) FROM ss GROUP BY 1, 2 ORDER BY 1, 3 DESC, 2`), args,
		func(r *sql.Rows) error {
			var entry, src string
			var n int
			if err := r.Scan(&entry, &src, &n); err != nil {
				return err
			}
			if i, ok := idx[entry]; ok && n > best[entry] {
				best[entry], rows[i].Top = n, src
			}
			return nil
		})
	if err != nil {
		return fmt.Errorf("entry sources: %w", err)
	}
	return nil
}

// firstTouchColumns credits conversions and revenue of the people in range to their first
// touch: convRate = converters / visitors whose first touch is the row's key (nil without a goal
// or without such visitors; both are people with a pageview in the range, see pvPeople),
// revenueMinor = the purchases in range, in the site's currency, of everyone with that first
// touch, visitor of the range or not, as the Revenue screen credits them. A buyer who never
// viewed a page has no first touch (a private visitor whose id changed before the purchase, or
// a purchase sent from a server): by source and by channel that money goes to Direct, as on the
// Revenue screen (firstTouch), and the other dims have no row for it. Such a person is no
// visitor, so no rate changes.
// conv, when not nil and the site has a goal, receives every key's converters (rows or not).
func firstTouchColumns(db DB, p Params, cte string, args []any, col string, rows []Row, conv map[string]int) error {
	goal, err := convGoal(db, p.Site, p.Conv)
	if err != nil {
		return err
	}
	cur, err := SiteCurrency(db, p.Site)
	if err != nil {
		return err
	}
	convExpr, gargs := "0", []any(nil)
	if goal != nil {
		var where string
		where, gargs = goalWhere(*goal)
		convExpr = "max(CASE WHEN " + where + " THEN 1 ELSE 0 END)"
	}
	ft, ftArgs := FirstTouch(db, p, "SELECT DISTINCT person FROM ev", nil)
	none := "''" // the key of a person without a first touch
	if col == ftCols["source"] || col == ftCols["channel"] {
		none = "'Direct'"
	}
	q := cte + ", " + ft + `, pp AS (SELECT person, ` + convExpr + ` AS conv, max(type='pageview') AS visitor,
  ` + sumMinor(`CASE WHEN `+purchaseWhere+` AND `+currencyExpr+`=? THEN `+amountMinorExpr+` END`) + ` AS rev
  FROM ev GROUP BY person)
SELECT CASE WHEN ft.person IS NULL THEN ` + none + ` ELSE ` + col + ` END, sum(pp.visitor), sum(pp.conv AND pp.visitor), ` + sumMinor("pp.rev") + `
FROM pp LEFT JOIN ft USING(person) GROUP BY 1`
	qargs := append(append(append(append([]any{}, args...), ftArgs...), gargs...), cur)
	idx := map[string]int{}
	for i, r := range rows {
		idx[r.Key] = i
		rows[i].RevenueMinor = new(int64) // the rate stays nil until someone's first touch is this key
	}
	err = forRows(db, q, qargs, func(r *sql.Rows) error {
		var key string
		var people, nconv int
		var rev int64
		if err := r.Scan(&key, &people, &nconv, &rev); err != nil {
			return err
		}
		if goal != nil && conv != nil {
			conv[key] = nconv
		}
		i, ok := idx[key]
		if !ok {
			return nil
		}
		rows[i].RevenueMinor = &rev
		if goal != nil && people > 0 {
			rate := float64(nconv) / float64(people)
			rows[i].ConvRate = &rate
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("first touch columns: %w", err)
	}
	return nil
}
