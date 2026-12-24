package query

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"trail/internal/store"
)

func ref(e store.Event, host string) store.Event { e.RefHost = host; return e }

func rowsByKey(t *testing.T, rows []Row) map[string]Row {
	t.Helper()
	m := map[string]Row{}
	for _, r := range rows {
		m[r.Key] = r
	}
	return m
}

func mustBreakdown(t *testing.T, p Params, dim string, evs ...store.Event) []Row {
	t.Helper()
	db := fixture(t, evs...)
	rows, err := Breakdown(db, p, dim, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestBreakdownExitRate(t *testing.T) {
	rows := mustBreakdown(t, around(), "exit",
		pv("A", "s1", "/a", t0), pv("A", "s1", "/a", t0+1000), // exit /a
		pv("B", "s2", "/a", t0), pv("B", "s2", "/b", t0+1000), // exit /b
		pv("C", "s3", "/a", t0), // exit /a
	)
	m := rowsByKey(t, rows)
	a := m["/a"]
	if a.Exits == nil || *a.Exits != 2 || *a.Views != 4 || *a.ExitRate != 0.5 || a.Pageviews != 4 {
		t.Fatalf("/a = %+v", a)
	}
	if b := m["/b"]; *b.ExitRate != 1 {
		t.Fatalf("/b = %+v", b)
	}
	if rows[0].Key != "/a" {
		t.Fatalf("order %+v", rows)
	}
}

func TestBreakdownEntryTopSource(t *testing.T) {
	rows := mustBreakdown(t, around(), "entry",
		ref(pv("A", "s1", "/docs", t0), "google.com"), pv("A", "s1", "/pricing", t0+1000),
		ref(pv("B", "s2", "/docs", t0), "google.de"),
		ref(pv("C", "s3", "/docs", t0), "github.com"),
		pv("D", "s4", "/", t0),
	)
	m := rowsByKey(t, rows)
	d := m["/docs"]
	if d.Entries == nil || *d.Entries != 3 || d.Top != "Google" || d.Visitors != 3 || d.Pageviews != 4 || *d.Sessions != 3 {
		t.Fatalf("/docs = %+v", d)
	}
	if _, ok := m["/pricing"]; ok {
		t.Fatal("/pricing is not an entry page")
	}
}

// The top source is the one that sends the most people: one person who came three times from
// Google does not outweigh two from GitHub.
func TestEntryTopSourceCountsPeople(t *testing.T) {
	rows := mustBreakdown(t, around(), "entry",
		ref(pv("A", "s1", "/", t0), "google.com"), ref(pv("A", "s2", "/", t0+1000), "google.com"), ref(pv("A", "s3", "/", t0+2000), "google.com"),
		ref(pv("B", "s4", "/", t0), "github.com"), ref(pv("C", "s5", "/", t0), "github.com"),
	)
	if r := rowsByKey(t, rows)["/"]; r.Top != "GitHub" || r.Visitors != 3 {
		t.Fatalf("/ = %+v, want GitHub on top of 3 visitors", r)
	}
}

func TestBreakdownSourceColumns(t *testing.T) {
	g := ref(pv("A", "s1", "/", t0-40*day), "google.com") // A's first touch: Google, long ago
	db := fixture(t,
		g, ref(pv("A", "s2", "/", t0), "x.com"), custom("A", "s2", "Signup", t0+10),
		purchase("A", "s2", t0+20, 19, ""),
		ref(pv("B", "s3", "/", t0), "x.com"), pv("B", "s3", "/docs", t0+1000),
	)
	goalOf(t, db, "Signup", "event", "Signup")
	rows, err := Breakdown(db, around(), "source", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	m := rowsByKey(t, rows)
	x := m["X"]
	// Traffic: both visits came from X. Credit: A converted and paid, but first touched Google.
	if x.Visitors != 2 || *x.Sessions != 2 || *x.Bounce != 0 || x.ConvRate == nil || *x.ConvRate != 0 || *x.RevenueMinor != 0 {
		t.Fatalf("X = %+v", x)
	}
	if gg, ok := m["Google"]; ok {
		t.Fatalf("Google has no visit in range: %+v", gg)
	}
	ch, err := Breakdown(db, around(), "channel", "", 10)
	if err != nil || len(ch) != 1 || ch[0].Key != "Social" {
		t.Fatalf("channel %+v %v", ch, err)
	}
	// Path rows carry no first-touch columns.
	pr, _ := Breakdown(db, around(), "path", "", 10)
	if pr[0].ConvRate != nil || pr[0].RevenueMinor != nil {
		t.Fatalf("path row %+v", pr[0])
	}
}

// A source whose visitors all first came from elsewhere has nobody to be a share of: no rate, not 0%.
func TestRateWithoutFirstTouchPeople(t *testing.T) {
	db := fixture(t,
		ref(pv("A", "s1", "/", t0-40*day), "google.com"),
		utm(pv("A", "s2", "/", t0), "partner", "email", "winter"), custom("A", "s2", "Signup", t0+10),
	)
	goalOf(t, db, "Signup", "event", "Signup")
	rows, err := Breakdown(db, around(), "source", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Visitors != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
	if r := rows[0]; r.ConvRate != nil || r.RevenueMinor == nil || *r.RevenueMinor != 0 {
		t.Fatalf("partner: rate %v, revenue %v; want none and 0", r.ConvRate, r.RevenueMinor)
	}
	cs, err := Campaigns(db, around())
	if err != nil || len(cs) != 1 || cs[0].ConvRate != nil {
		t.Fatalf("campaigns %+v %v", cs, err)
	}
}

func TestBreakdownFirstTouchRevenue(t *testing.T) {
	db := fixture(t,
		ref(pv("A", "s1", "/", t0), "google.com"), purchase("A", "s1", t0+1, 49, ""),
		ref(pv("B", "s2", "/", t0), "google.com"),
	)
	goalOf(t, db, "Buy", "event", "Purchase")
	rows, err := Breakdown(db, around(), "source", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if r := rows[0]; r.Key != "Google" || *r.RevenueMinor != 4900 || *r.ConvRate != 0.5 {
		t.Fatalf("%+v", r)
	}
}

func TestBreakdownCityCarriesCountry(t *testing.T) {
	a := pv("A", "s1", "/", t0)
	a.Country, a.Region, a.City = "IN", "Maharashtra", "Mumbai"
	rows := mustBreakdown(t, around(), "city", a)
	if len(rows) != 1 || rows[0].Key != "Mumbai" || rows[0].Country != "IN" || rows[0].Region != "Maharashtra" {
		t.Fatalf("%+v", rows)
	}
}

func TestEventDimIncludesOutbound(t *testing.T) {
	out := store.Event{Type: "outbound", Name: "https://github.com/", AnonID: "A", SessionID: "s1", TS: t0 + 10}
	db := fixture(t, pv("A", "s1", "/", t0), out, custom("B", "s2", "Signup", t0), pv("B", "s2", "/", t0))
	before := mustStats(t, db, around())
	rows, err := Breakdown(db, around(), "event", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	m := rowsByKey(t, rows)
	if m["Outbound link"].Total != 1 || m["Signup"].Total != 1 {
		t.Fatalf("%+v", rows)
	}
	if before.Bounce != 0.5 {
		t.Fatalf("outbound click must not engage: bounce %v", before.Bounce)
	}
	p := around()
	p.Filters = map[string]string{"event": "Outbound link"}
	if s := mustStats(t, db, p); s.Visitors != 1 || s.Pageviews != 1 {
		t.Fatalf("outbound filter %+v", s.Totals)
	}
}

func TestGoalFilterSessionScoped(t *testing.T) {
	db := fixture(t,
		pv("A", "s1", "/", t0), pv("A", "s1", "/pricing", t0+1000),
		pv("A", "s2", "/", t0+2000), // same person, other session without the goal
		pv("B", "s3", "/", t0),
	)
	g := goalOf(t, db, "Pricing", "page", "/pricing")
	p := around()
	p.Filters = map[string]string{"goal": strconv.FormatInt(g.ID, 10)}
	s := mustStats(t, db, p)
	if s.Visitors != 1 || s.Pageviews != 2 || s.Sessions != 1 {
		t.Fatalf("%+v", s.Totals)
	}
	rows, err := Breakdown(db, around(), "goal", "", 10)
	if err != nil || len(rows) != 1 || rows[0].Key != "Pricing" || rows[0].Visitors != 1 || rows[0].Total != 1 {
		t.Fatalf("goal rows %+v %v", rows, err)
	}
}

// Breakdown keys goal rows by name, so the dashboard, MCP and API callers filter by name; ids keep working.
func TestGoalFilterByNameOrID(t *testing.T) {
	other := pv("Z", "z1", "/pricing", t0)
	other.SiteID = "other"
	db := fixture(t,
		pv("A", "s1", "/", t0), pv("A", "s1", "/pricing", t0+1000),
		pv("B", "s2", "/", t0), pv("B", "s2", "/docs", t0+1000), pv("C", "s3", "/docs", t0),
		other,
	)
	pricing := goalOf(t, db, "Pricing", "page", "/pricing")
	// A goal named with the digits of another goal's id: the name wins.
	docs := goalOf(t, db, strconv.FormatInt(pricing.ID, 10), "page", "/docs")
	elsewhere, err := CreateGoal(db, "other", Goal{Name: "Elsewhere", Kind: "page", Match: "/pricing"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		filter   string
		visitors int
	}{
		{"Pricing", 1},
		{docs.Name, 2},
		{strconv.FormatInt(docs.ID, 10), 2},
		{"pricing", 0},
		{"__deleted__", 0},
		{"Elsewhere", 0},
		{strconv.FormatInt(elsewhere.ID, 10), 0},
	} {
		p := around()
		p.Filters = map[string]string{"goal": c.filter}
		if s := mustStats(t, db, p); s.Visitors != c.visitors {
			t.Errorf("goal=%q: %d visitors, want %d", c.filter, s.Visitors, c.visitors)
		}
	}
	rows, err := Breakdown(db, around(), "goal", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		p := around()
		p.Filters = map[string]string{"goal": r.Key}
		if s := mustStats(t, db, p); s.Visitors != r.Visitors {
			t.Errorf("row %q shows %d people, its own filter keeps %d", r.Key, r.Visitors, s.Visitors)
		}
	}
}

func TestDowHourFilter(t *testing.T) {
	mon := at(2026, 11, 16, 9, 30) // Monday 09:30 IST
	db := fixture(t, pv("A", "s1", "/", mon), pv("B", "s2", "/", mon+hour), pv("C", "s3", "/", mon+day))
	p := params(mon-hour, mon+2*day)
	p.Filters = map[string]string{"dow": "0", "hour": "9"}
	if s := mustStats(t, db, p); s.Visitors != 1 {
		t.Fatalf("visitors %d", s.Visitors)
	}
	rows, err := Breakdown(db, params(mon-hour, mon+2*day), "dow", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if m := rowsByKey(t, rows); m["0"].Visitors != 2 || m["1"].Visitors != 1 {
		t.Fatalf("dow rows %+v", rows)
	}
	hr, _ := Breakdown(db, params(mon-hour, mon+2*day), "hour", "", 10)
	if m := rowsByKey(t, hr); m["9"].Visitors != 2 || m["10"].Visitors != 1 {
		t.Fatalf("hour rows %+v", hr)
	}
}

func TestSessionFilters(t *testing.T) {
	db := fixture(t,
		ref(pv("A", "s1", "/docs", t0), "chatgpt.com"), pv("A", "s1", "/pricing", t0+1000),
		pv("B", "s2", "/", t0), pv("B", "s2", "/pricing", t0+1000),
	)
	for _, c := range []struct{ dim, val string }{
		{"source", "ChatGPT"}, {"channel", "AI"}, {"ai_source", "ChatGPT"}, {"entry", "/docs"}, {"referrer", "chatgpt.com"},
	} {
		p := around()
		p.Filters = map[string]string{c.dim: c.val}
		if s := mustStats(t, db, p); s.Visitors != 1 || s.Pageviews != 2 {
			t.Errorf("%s=%s: %+v", c.dim, c.val, s.Totals)
		}
	}
	p := around()
	p.Filters = map[string]string{"source": "Direct"}
	if s := mustStats(t, db, p); s.Visitors != 1 || s.Pageviews != 2 {
		t.Errorf("source=Direct: %+v", s.Totals)
	}
	p.Filters = map[string]string{"exit": "/pricing"}
	if s := mustStats(t, db, p); s.Visitors != 2 {
		t.Errorf("exit: %+v", s.Totals)
	}
}

func TestBreakdownNewDimsAllowed(t *testing.T) {
	db := fixture(t, pv("A", "s1", "/", t0))
	for _, d := range []string{"path", "route", "host", "entry", "exit", "referrer", "source", "channel", "ai_source",
		"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content", "country", "region", "city",
		"device", "browser", "os", "event", "goal", "dow", "hour"} {
		if _, err := Breakdown(db, around(), d, "x", 10); err != nil {
			t.Errorf("%s: %v", d, err)
		}
		p := around()
		p.Filters = map[string]string{d: "x"}
		if _, err := Stats(db, p); err != nil {
			t.Errorf("filter %s: %v", d, err)
		}
	}
}

// With a page filter the Exit pages list shows where the sessions that viewed the page left (#23).
// It read the filtered rows, which hold only the page itself, so every session that viewed the
// page counted as an exit on it: here 2 exits on /pricing at 100%, and /docs was missing.
func TestExitPagesUnderAPageFilter(t *testing.T) {
	host := func(e store.Event, h string) store.Event { e.Host = h; return e }
	evs := []store.Event{
		host(pv("A", "s1", "/", t0), "a.example"), host(pv("A", "s1", "/pricing", t0+minute), "a.example"),
		host(pv("A", "s1", "/docs", t0+2*minute), "b.example"), // viewed /pricing, left from /docs
		host(pv("B", "s2", "/pricing", t0), "a.example"),       // left from /pricing
		host(pv("C", "s3", "/blog", t0), "b.example"),          // never saw /pricing
	}
	db := fixture(t, evs...)
	for _, c := range []struct{ dim, val, cond string }{
		{"path", "/pricing", "path='/pricing'"}, {"route", "/pricing", "route='/pricing'"}, {"host", "a.example", "host='a.example'"},
	} {
		p := around()
		p.Filters = map[string]string{c.dim: c.val}
		rows, err := Breakdown(db, p, "exit", "", 10)
		if err != nil {
			t.Fatal(err)
		}
		// The same numbers straight from the table: the last pageview of each session that viewed
		// the page, and every pageview of those sessions.
		want := map[string][2]int{}
		err = forRows(db, `WITH keep AS (SELECT DISTINCT session_id FROM events WHERE site_id='s' AND type='pageview' AND `+c.cond+`),
last AS (SELECT session_id, max(ts), path FROM events WHERE type='pageview' AND session_id IN (SELECT session_id FROM keep) GROUP BY session_id)
SELECT l.path, count(*), (SELECT count(*) FROM events v WHERE v.type='pageview' AND v.path=l.path AND v.session_id IN (SELECT session_id FROM keep))
FROM last l GROUP BY l.path`, nil, func(r *sql.Rows) error {
			var k string
			var exits, views int
			if err := r.Scan(&k, &exits, &views); err != nil {
				return err
			}
			want[k] = [2]int{exits, views}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(want) != 2 || want["/docs"] != [2]int{1, 1} || want["/pricing"] != [2]int{1, 2} {
			t.Fatalf("%s: direct SQL %v", c.dim, want)
		}
		got := map[string][2]int{}
		for _, r := range rows {
			got[r.Key] = [2]int{*r.Exits, *r.Views}
			if rate := float64(*r.Exits) / float64(*r.Views); *r.ExitRate != rate {
				t.Errorf("%s filter: %s exit rate %v, want %v", c.dim, r.Key, *r.ExitRate, rate)
			}
		}
		if len(got) != len(want) || got["/docs"] != want["/docs"] || got["/pricing"] != want["/pricing"] {
			t.Errorf("%s filter: exits and views %v, direct SQL %v", c.dim, got, want)
		}
		// The Sessions list under the same filter names the same exit pages.
		ss, _, err := Sessions(db, p, "")
		if err != nil {
			t.Fatal(err)
		}
		exits := map[string]int{}
		for _, s := range ss {
			exits[s.Exit]++
		}
		for k, w := range want {
			if exits[k] != w[0] {
				t.Errorf("%s filter: sessions list has %d exits on %s, breakdown %d", c.dim, exits[k], k, w[0])
			}
		}
	}
}

// A buyer who never viewed a page (a private visitor whose purchase falls after midnight or after
// a restart, when the id is new, or a purchase sent from a server) has no first touch. The Revenue
// screen credits such a purchase to Direct; Acquisition left the money out, so the two disagreed on
// the Direct row. Both credit Direct now, by source and by channel, and the conversion rate still
// counts visitors only: the buyer is no visitor of the range.
func TestAcquisitionCreditsABuyerWithoutAPageviewToDirect(t *testing.T) {
	db := fixture(t,
		pv("D", "d1", "/", t0), purchase("D", "d1", t0+1, 10, ""), // a direct visitor who buys
		pv("E", "e1", "/", t0), // a direct visitor who does not
		ref(pv("G", "g1", "/", t0), "google.com"), purchase("G", "g1", t0+1, 49, ""),
		purchase("N", "n1", t0+2, 70, ""), // no pageview, ever
	)
	goalOf(t, db, "Buy", "event", "Purchase")
	p := around()
	var total int64
	if err := db.QueryRow(`SELECT sum(CAST(round(json_extract(props,'$.amount')*100) AS INTEGER)) FROM events
WHERE site_id='s' AND name='Purchase' AND ts BETWEEN ? AND ?`, p.From, p.To).Scan(&total); err != nil {
		t.Fatal(err)
	}
	for _, dim := range []string{"source", "channel"} {
		acq, err := Breakdown(db, p, dim, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		rev, err := RevenueBreakdown(db, p, dim)
		if err != nil {
			t.Fatal(err)
		}
		a := rowsByKey(t, acq)
		var sum int64
		for _, r := range rev {
			row, ok := a[r.Key]
			if !ok || row.RevenueMinor == nil || *row.RevenueMinor != r.RevenueMinor {
				t.Errorf("%s %s: Revenue credits %d, Acquisition %+v", dim, r.Key, r.RevenueMinor, row.RevenueMinor)
			}
			sum += r.RevenueMinor
		}
		if d := a["Direct"]; d.RevenueMinor == nil || *d.RevenueMinor != 8000 || d.Visitors != 2 || d.ConvRate == nil || *d.ConvRate != 0.5 {
			t.Errorf("%s Direct: %+v, want revenue 8000, 2 visitors and a conversion rate of 0.5", dim, d)
		}
		if sum != total || total != 12900 {
			t.Errorf("%s: credited %d, direct SQL %d, want 12900", dim, sum, total)
		}
	}
	// The other first-touch dims have no row for a person without a first touch, as before.
	for _, dim := range []string{"entry", "country", "device", "utm_campaign", "ai_source"} {
		rows, err := Breakdown(db, p, dim, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, r := range rows {
			if r.RevenueMinor != nil {
				sum += *r.RevenueMinor
			}
		}
		if len(rows) > 0 && sum != 5900 {
			t.Errorf("%s: revenue %d over %d rows, want 5900 (the two buyers with a first touch)", dim, sum, len(rows))
		}
	}
}

// The Acquisition tiles count people, not rows: A comes from Google and directly, B from two AI
// assistants, C by two campaigns, D only directly, E with a campaign name alone.
func TestAcquisitionCountsPeopleOnce(t *testing.T) {
	utm := func(e store.Event, source, campaign string) store.Event {
		e.UTMSource, e.UTMCampaign = source, campaign
		return e
	}
	db := fixture(t,
		ref(pv("A", "a1", "/", t0), "google.com"), pv("A", "a2", "/", t0+minute),
		ref(pv("B", "b1", "/", t0), "chatgpt.com"), ref(pv("B", "b2", "/", t0+minute), "claude.ai"),
		utm(pv("C", "c1", "/", t0), "news", "one"), utm(pv("C", "c2", "/", t0+minute), "news", "two"),
		pv("D", "d1", "/", t0),
		utm(pv("E", "e1", "/", t0), "", "poster"),
	)
	got, err := Acquisition(db, around())
	if err != nil || got != (AcquisitionResult{Referred: 4, AI: 1, Tagged: 2}) {
		t.Fatalf("%+v, %v", got, err)
	}
	p := around()
	p.Filters = map[string]string{"source": "Google"}
	if got, err := Acquisition(db, p); err != nil || got != (AcquisitionResult{Referred: 1}) {
		t.Fatalf("filtered: %+v, %v", got, err)
	}
}

// A page's row and the page's own report count the same people: those who viewed it (#470).
func TestPageRowsAgreeWithTheirReport(t *testing.T) {
	at := func(e store.Event, path string) store.Event {
		e.Path, e.Route, e.Country, e.Device = path, path, "IN", "mobile"
		return e
	}
	db := fixture(t,
		pv("A", "a1", "/pricing", t0), pv("A", "a1", "/signup", t0+1000),
		pv("B", "b1", "/pricing", t0), at(custom("B", "b1", "Signup", t0+1000), "/signup"),
		pv("C", "c1", "/pricing", t0), at(identify("C", "c1", "u@x.com", t0+1000), "/signup"),
		pv("D", "d1", "/pricing", t0), at(purchase("D", "d1", t0+1000, 9, ""), "/buy"),
	)
	for _, dim := range []string{"path", "route", "country", "device", "hour"} {
		rows, err := Breakdown(db, around(), dim, "", 10)
		if err != nil || len(rows) == 0 {
			t.Fatalf("%s: %v %v", dim, rows, err)
		}
		for _, r := range rows {
			p := around()
			p.Filters = map[string]string{dim: r.Key}
			s := mustStats(t, db, p)
			if r.Visitors != s.Visitors || r.Pageviews != s.Pageviews || *r.Sessions != s.Sessions {
				t.Errorf("%s %s: row %d visitors %d views %d sessions, its report %d, %d, %d", dim, r.Key,
					r.Visitors, r.Pageviews, *r.Sessions, s.Visitors, s.Pageviews, s.Sessions)
			}
		}
		if _, ok := rowsByKey(t, rows)["/buy"]; ok {
			t.Errorf("%s: /buy was never viewed", dim)
		}
	}
}

// offset pages through a breakdown and through the campaigns, and both say how many rows there
// are (#277): offset was ignored, so every page was the first one.
func TestBreakdownAndCampaignsPage(t *testing.T) {
	var evs []store.Event
	for i := range 7 {
		for v := range i + 1 { // page /p6 has 7 visitors, /p0 one
			e := landing(fmt.Sprintf("a%d-%d", i, v), fmt.Sprintf("s%d-%d", i, v), fmt.Sprintf("/p%d", i), "news.ycombinator.com", t0+int64(v))
			e.UTMSource, e.UTMCampaign = "mail", fmt.Sprintf("c%d", i)
			evs = append(evs, e)
		}
	}
	db := fixture(t, evs...)
	for name, page := range map[string]func(Params) ([]string, int, error){
		"path": func(p Params) ([]string, int, error) { return breakdownKeys(BreakdownPage(db, p, "path", "")) },
		// The filter keeps the 7 paths; the search is part of the total.
		"entry": func(p Params) ([]string, int, error) { return breakdownKeys(BreakdownPage(db, p, "entry", "/P")) },
		"exit":  func(p Params) ([]string, int, error) { return breakdownKeys(BreakdownPage(db, p, "exit", "/p")) },
		"campaigns": func(p Params) ([]string, int, error) {
			rows, total, err := CampaignsPage(db, p)
			var keys []string
			for _, r := range rows {
				keys = append(keys, r.Campaign)
			}
			return keys, total, err
		},
	} {
		var got []string
		for offset := 0; offset < 9; offset += 3 {
			p := around()
			p.Limit, p.Offset = 3, offset
			keys, total, err := page(p)
			if err != nil || total != 7 {
				t.Fatalf("%s from %d: total %d, %v; want 7", name, offset, total, err)
			}
			got = append(got, keys...)
		}
		if len(got) != 7 || !strings.HasSuffix(got[0], "6") || !strings.HasSuffix(got[3], "3") || !strings.HasSuffix(got[6], "0") {
			t.Errorf("%s, three pages: %v, want 6 down to 0", name, got)
		}
		p := around()
		p.Limit, p.Offset = 3, 50
		if keys, total, err := page(p); err != nil || len(keys) != 0 || total != 7 {
			t.Errorf("%s past the end: %v of %d, %v", name, keys, total, err)
		}
	}
	p := around()
	p.Limit = 3
	if rows, total, err := BreakdownPage(db, p, "path", "no such page"); err != nil || rows == nil || len(rows) != 0 || total != 0 {
		t.Errorf("no match: %v of %d, %v", rows, total, err)
	}
}

func breakdownKeys(rows []Row, total int, err error) ([]string, int, error) {
	var keys []string
	for _, r := range rows {
		keys = append(keys, r.Key)
	}
	return keys, total, err
}

// The q of a breakdown and of the visitors list ignores case for every letter, not only A to Z (#291).
func TestSearchIgnoresCaseOfEveryLetter(t *testing.T) {
	a, b := pv("Ärger@x.de", "s1", "/", t0), pv("B", "s2", "/", t0)
	a.City, b.City = "São Paulo", "МОСКВА"
	db := fixture(t, a, b)
	for q, want := range map[string]string{"SÃO": "São Paulo", "são p": "São Paulo", "москва": "МОСКВА", "Paulo": "São Paulo"} {
		if rows, err := Breakdown(db, around(), "city", q, 10); err != nil || len(rows) != 1 || rows[0].Key != want {
			t.Errorf("city %q: %+v, %v; want %s", q, rows, err, want)
		}
	}
	if rows, err := Breakdown(db, around(), "exit", "/", 10); err != nil || len(rows) != 1 {
		t.Errorf("exit: %+v, %v", rows, err)
	}
	for _, q := range []string{"ÄRGER", "ärger", "ärGER@X"} {
		if people, total, err := Visitors(db, around(), q); err != nil || total != 1 || len(people) != 1 || people[0].Person != "Ärger@x.de" {
			t.Errorf("visitors %q: %+v of %d, %v", q, people, total, err)
		}
	}
}

// One source written in two ways is one row, and a filter finds it however it is written (U11).
func TestSourceSpellingsAreOneRow(t *testing.T) {
	visit := func(anon, host, utm string) store.Event {
		e := ref(pv(anon, anon, "/", t0), host)
		e.UTMSource = utm
		return e
	}
	db := fixture(t, visit("A", "www.google.com", ""), visit("B", "", "google"), visit("C", "", "Newsletter"), visit("D", "", "newsletter"),
		visit("E", "", "ChatGPT.com"), visit("F", "chatgpt.com", ""))
	rows, err := Breakdown(db, around(), "source", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, r := range rows {
		got[r.Key] = r.Visitors
	}
	if fmt.Sprint(got) != "map[ChatGPT:2 Google:2 newsletter:2]" {
		t.Errorf("sources %v", got)
	}
	for _, v := range []string{"Google", "google", "Newsletter", "newsletter", "ChatGPT"} {
		p := around()
		p.Filters = map[string]string{"source": v}
		if n := mustStats(t, db, p).Visitors; n != 2 {
			t.Errorf("source=%s keeps %d visitors, want 2", v, n)
		}
	}
	if tags, err := Breakdown(db, around(), "utm_source", "", 50); err != nil || len(tags) != 4 {
		t.Errorf("the tags are kept as sent: %d rows, %v", len(tags), err)
	}
}

// Most visits carry no utm_source. Each rule of the source list asked for lower(utm_source) of every such visit,
// which made the reports that name a source slower (AI visibility went over its budget). The empty tag is
// turned away before lower() runs.
func TestSourceRulesSkipLowerWithoutTag(t *testing.T) {
	for name, expr := range map[string]string{"source": sourceNameExpr, "channel": channelExpr, "ai_source": aiSourceExpr} {
		n := strings.Count(expr, "lower(utm_source) IN")
		if n == 0 || n != strings.Count(expr, "utm_source!='' AND lower(utm_source) IN") {
			t.Errorf("%s: %d rules compare lower(utm_source), %d of them after utm_source!=''", name, n,
				strings.Count(expr, "utm_source!='' AND lower(utm_source) IN"))
		}
	}
}
