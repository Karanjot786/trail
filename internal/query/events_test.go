package query

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"trail/internal/store"
)

// b3Win is a Params with a resolved day-bucket window [from, to] and, when prevFrom < prevTo,
// a comparison window. The clock sits at to.
func b3Win(from, to, prevFrom, prevTo int64) Params {
	p := params(from, to)
	p.Win = Window{Key: "test", From: from, To: to, Bucket: "day", TZ: "Asia/Kolkata"}
	if prevFrom < prevTo {
		p.Win.PrevFrom, p.Win.PrevTo = &prevFrom, &prevTo
	}
	p.Now = time.UnixMilli(to)
	return p
}

func ev(anon, sess, name, props string, ts int64) store.Event {
	return store.Event{Type: "event", AnonID: anon, SessionID: sess, Name: name, Props: props, Path: "/", TS: ts}
}

func outbound(anon, sess, url string, ts int64) store.Event {
	return store.Event{Type: "outbound", AnonID: anon, SessionID: sess, Props: `{"url":"` + url + `"}`, Path: "/", TS: ts}
}

func TestEventCatalogueCountsAndProps(t *testing.T) {
	db := fixture(t,
		ev("A", "sa", "Signup", `{"plan":"pro"}`, t0),
		ev("A", "sa", "Signup", `{"plan":"pro"}`, t0+minute),
		ev("B", "sb", "Signup", `{"plan":"free","n":3}`, t0+2*minute),
		ev("B", "sb", "Copy Code", ``, t0+3*minute),
		pv("C", "sc", "/", t0),
	)
	rows, err := EventCatalogue(db, around())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	s := rows[0]
	if s.Name != "Signup" || s.Kind != "custom" || s.Count != 3 || s.People != 2 || s.LastSeen != t0+2*minute {
		t.Fatalf("signup %+v", s)
	}
	if len(s.Props) != 2 || s.Props[0].Key != "plan" || s.Props[0].Distinct != 2 || s.Props[0].Top[0] != "pro" {
		t.Fatalf("props %+v", s.Props)
	}
	if rows[1].Name != "Copy Code" || rows[1].Props == nil || len(rows[1].Props) != 0 {
		t.Fatalf("copy %+v", rows[1])
	}
}

func TestEventCatalogueOutboundRow(t *testing.T) {
	db := fixture(t,
		outbound("A", "sa", "https://github.com/x", t0),
		outbound("B", "sb", "https://github.com/y", t0+minute),
		outbound("B", "sb", "https://x.com/z", t0+2*minute),
		ev("A", "sa", "Signup", ``, t0),
	)
	rows, err := EventCatalogue(db, around())
	if err != nil {
		t.Fatal(err)
	}
	var o *EventRow
	for i := range rows {
		if rows[i].Name == "Outbound link" {
			o = &rows[i]
		}
	}
	if o == nil || o.Kind != "outbound" || o.Count != 3 || o.People != 2 {
		t.Fatalf("outbound %+v", rows)
	}
	if len(o.Props) != 1 || o.Props[0].Key != "host" || o.Props[0].Distinct != 2 || o.Props[0].Top[0] != "github.com" {
		t.Fatalf("host prop %+v", o.Props)
	}
	if rows[0].Name != "Outbound link" {
		t.Fatalf("sorted by count: %+v", rows)
	}
}

func TestEventDetailLatest15NewestFirst(t *testing.T) {
	var evs []store.Event
	for i := range 20 {
		evs = append(evs, ev("A", "sa", "Signup", `{"i":`+string(rune('0'+i%10))+`}`, t0+int64(i)*minute))
	}
	evs = append(evs, ev("B", "sb", "Signup", `{"plan":"pro"}`, t0-2*day)) // previous period
	db := fixture(t, evs...)
	from := t0 - 12*hour
	p := b3Win(from, t0+12*hour, from-3*day, from-1)
	d, err := EventDetail(db, p, "Signup")
	if err != nil {
		t.Fatal(err)
	}
	if d.Count != 20 || d.People != 1 || d.Prev == nil || d.Prev.Count != 1 || d.Prev.People != 1 {
		t.Fatalf("counts %+v prev %+v", d, d.Prev)
	}
	if len(d.Latest) != 15 || d.Latest[0].TS != t0+19*minute || d.Latest[14].TS != t0+5*minute {
		t.Fatalf("latest %+v", d.Latest)
	}
	if d.Latest[0].Label == "" || d.Latest[0].SessionID != "sa" {
		t.Fatalf("latest row %+v", d.Latest[0])
	}
	var sum float64
	for _, pt := range d.Series {
		if pt.V != nil {
			sum += *pt.V
		}
	}
	if sum != 20 || len(d.PrevSeries) == 0 {
		t.Fatalf("series sum %v prev %d", sum, len(d.PrevSeries))
	}
	if len(d.Props) != 1 || d.Props[0].Key != "i" || len(d.Props[0].Rows) != 10 {
		t.Fatalf("props %+v", d.Props)
	}
}

func TestEventDetailUnknownName(t *testing.T) {
	db := fixture(t, ev("A", "sa", "Signup", ``, t0))
	d, err := EventDetail(db, around(), "Nope")
	if err != nil {
		t.Fatal(err)
	}
	if d.Count != 0 || d.People != 0 || d.Series == nil || d.Props == nil || d.Latest == nil || len(d.Latest) != 0 {
		t.Fatalf("got %+v", d)
	}
}

func TestEventPropsHostileKeys(t *testing.T) {
	long := strings.Repeat("x", 2048)
	db := fixture(t, ev("A", "sa", "Hostile", `{"a'b\"":"`+long+`"}`, t0))
	d, err := EventDetail(db, around(), "Hostile")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Props) != 1 || d.Props[0].Key != `a'b"` || d.Props[0].Rows[0].Value != long {
		t.Fatalf("props %+v", d.Props)
	}
	if d.Latest[0].Props[`a'b"`] != long {
		t.Fatalf("latest props %+v", d.Latest[0].Props)
	}
	rows, err := EventCatalogue(db, around())
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Props[0].Key != `a'b"` || rows[0].Props[0].Top[0] != long {
		t.Fatalf("catalogue %+v", rows[0].Props)
	}
}

func TestEventDetailOutbound(t *testing.T) {
	db := fixture(t, outbound("A", "sa", "https://github.com/x", t0), outbound("B", "sb", "https://github.com/y", t0))
	d, err := EventDetail(db, around(), "Outbound link")
	if err != nil {
		t.Fatal(err)
	}
	if d.Count != 2 || len(d.Props) != 1 || d.Props[0].Rows[0].Value != "github.com" || d.Props[0].Rows[0].People != 2 {
		t.Fatalf("got %+v", d)
	}
	if d.Latest[0].Props["host"] != "github.com" {
		t.Fatalf("latest %+v", d.Latest[0])
	}
}

func TestBucketValuesNullFuture(t *testing.T) {
	db := fixture(t, ev("A", "sa", "Signup", ``, t0))
	from := time.Date(2026, 11, 19, 0, 0, 0, 0, ist).UnixMilli()
	p := b3Win(from, from+day-1, 0, 0)
	p.Win.Bucket = "hour"
	p.Now = time.UnixMilli(t0 + 5*minute) // 10:05
	d, err := EventDetail(db, p, "Signup")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Series) != 24 || d.Series[10].V == nil || *d.Series[10].V != 1 || d.Series[11].V != nil {
		t.Fatalf("series %+v", d.Series)
	}
	if d.Prev != nil || len(d.PrevSeries) != 0 {
		t.Fatalf("no comparison expected")
	}
}

// An event sent without a name (trail.track(”) or an empty data-trail attribute) is not an event
// on any screen (#28). The Events list showed it as a row with no name that could not be opened
// or filtered, while the Overview's Events panel left it out, so the two lists disagreed, and
// "people who sent an event" counted someone with nothing to show for it.
func TestNamelessEventIsNowhere(t *testing.T) {
	db := fixture(t,
		pv("A", "sa", "/", t0), ev("A", "sa", "", `{"plan":"pro"}`, t0+minute), ev("A", "sa", "", ``, t0+2*minute),
		pv("B", "sb", "/", t0), ev("B", "sb", "Signup", `{"plan":"free"}`, t0+minute), ev("B", "sb", "", `{"plan":"pro"}`, t0+2*minute),
		pv("C", "sc", "/", t0), outbound("C", "sc", "https://x.org/a", t0+minute),
	)
	p := b3Win(t0-hour, t0+hour, 0, 0)
	rows, err := EventCatalogue(db, p)
	if err != nil {
		t.Fatal(err)
	}
	// The names straight from the table, as the list should show them.
	want := map[string]int{}
	if err := forRows(db, `SELECT CASE WHEN type='outbound' THEN 'Outbound link' ELSE name END, count(*) FROM events
WHERE site_id='s' AND (type='outbound' OR (type='event' AND name<>'')) GROUP BY 1`, nil, func(r *sql.Rows) error {
		var k string
		var n int
		if err := r.Scan(&k, &n); err != nil {
			return err
		}
		want[k] = n
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, r := range rows {
		got[r.Name] = r.Count
		if r.Name == "Signup" && (len(r.Props) != 1 || r.Props[0].Distinct != 1 || r.Props[0].Top[0] != "free") {
			t.Errorf("Signup props %+v, want plan=free only", r.Props)
		}
	}
	if len(want) != 2 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events list %v, direct SQL %v", got, want)
	}
	panel, err := Breakdown(db, p, "event", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	inPanel := map[string]int{}
	for _, r := range panel {
		inPanel[r.Key] = r.Total
	}
	if fmt.Sprint(inPanel) != fmt.Sprint(got) {
		t.Errorf("Overview events panel %v, events list %v", inPanel, got)
	}
	// B and C sent an event; A sent only nameless ones.
	if st := mustStats(t, db, p); st.EventPeople != 2 {
		t.Errorf("%d people sent an event, want 2", st.EventPeople)
	}
}

// A site's own event named "Outbound link" and the built-in row for outbound clicks are two rows
// with the same name; each keeps its own properties (#468). The property totals were kept by name
// alone, so both rows showed plan and host together.
func TestOutboundRowKeepsItsOwnProperties(t *testing.T) {
	db := fixture(t,
		pv("A", "sa", "/", t0), ev("A", "sa", "Outbound link", `{"plan":"pro"}`, t0+minute),
		pv("B", "sb", "/", t0), outbound("B", "sb", "https://x.org/a", t0+minute),
	)
	rows, err := EventCatalogue(db, b3Win(t0-hour, t0+hour, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		keys := []string{}
		for _, p := range r.Props {
			keys = append(keys, p.Key+"="+strings.Join(p.Top, ","))
		}
		got[r.Kind] = fmt.Sprintf("%s x%d %v", r.Name, r.Count, keys)
	}
	want := map[string]string{"custom": "Outbound link x1 [plan=pro]", "outbound": "Outbound link x1 [host=x.org]"}
	if len(rows) != 2 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}

// Every list that is cut says how many entries there are (#293). Nothing told a reader of the API
// or MCP that the 50 pages, 50 property values or 20 paths it got were not all.
func TestCutListsCarryTheirTotal(t *testing.T) {
	withCrawlerInfo(t)
	var evs []store.Event
	for i := range 60 {
		id := fmt.Sprintf("p%02d", i)
		page := landing(id, "s"+id, "/land/"+id, id+".example.org", t0+int64(i))
		e := store.Event{Type: "event", Name: "Signup", AnonID: id, SessionID: "s" + id, Path: "/", TS: t0 + 1000 + int64(i),
			Props: fmt.Sprintf(`{"plan":"%s","one":1,"k%d":1}`, id, i)}
		evs = append(evs, page, e)
	}
	db := fixture(t, evs...)
	for i := range 60 {
		hit(t, db, t0, "GPTBot", fmt.Sprintf("/crawled/%d", i), 1)
		if _, err := db.Exec(`INSERT INTO events(site_id, ts, type, anon_id, session_id, path, env, is_bot, agent, agent_via)
VALUES('s',?,'pageview',?,?,?,'production',1,'chatgpt-agent','ua')`, t0, fmt.Sprint("ag", i), fmt.Sprint("ag", i), fmt.Sprint("/agent/", i)); err != nil {
			t.Fatal(err)
		}
	}
	g := goalOf(t, db, "Signup", "event", "Signup")
	p := thirtyDays()
	ev, err := EventDetail(db, p, "Signup")
	if err != nil {
		t.Fatal(err)
	}
	if ev.PropsTotal != 62 || len(ev.Props) != 20 { // plan, one and k0 to k59
		t.Errorf("properties: %d of %d, want 20 of 62", len(ev.Props), ev.PropsTotal)
	}
	for _, pr := range ev.Props[:2] {
		if want := map[string]int{"plan": 60, "one": 1}[pr.Key]; pr.Distinct != want || len(pr.Rows) != min(want, 50) {
			t.Errorf("values of %s: %d of %d, want %d", pr.Key, len(pr.Rows), pr.Distinct, want)
		}
	}
	gd, err := GoalDetail(db, p, g.ID)
	if err != nil || len(gd.Sources) != 50 || gd.SourcesTotal != 60 || len(gd.Landings) != 50 || gd.LandingsTotal != 60 {
		t.Errorf("goal: %d of %d sources, %d of %d landings, %v", len(gd.Sources), gd.SourcesTotal, len(gd.Landings), gd.LandingsTotal, err)
	}
	paths, err := PathsToGoal(db, p, g.ID)
	if err != nil || len(paths.Rows) != 20 || paths.RowsTotal != 60 {
		t.Errorf("paths: %d of %d, %v", len(paths.Rows), paths.RowsTotal, err)
	}
	cr, err := Crawlers(db, p)
	if err != nil || len(cr.Pages) != 50 || cr.PagesTotal != 60 {
		t.Errorf("crawled pages: %d of %d, %v", len(cr.Pages), cr.PagesTotal, err)
	}
	ag, err := Agents(db, p)
	if err != nil || len(ag.Pages) != 50 || ag.PagesTotal != 60 || len(ag.Latest) != 50 || ag.Sessions != 60 {
		t.Errorf("agents: %d of %d pages, %d of %d sessions, %v", len(ag.Pages), ag.PagesTotal, len(ag.Latest), ag.Sessions, err)
	}
	av, err := AIVisibility(db, p)
	if err != nil || len(av.Pages) != 50 || av.PagesTotal != 60 {
		t.Errorf("ai visibility: %d of %d pages, %v", len(av.Pages), av.PagesTotal, err)
	}
}

// A submitted form (data-forms) is an event named by its id, on every screen (#148).
func TestFormSubmitIsAnEvent(t *testing.T) {
	form := func(anon, name string, ts int64) store.Event {
		return store.Event{Type: "form", AnonID: anon, SessionID: anon, Name: name, Path: "/contact", TS: ts}
	}
	db := fixture(t,
		pv("A", "A", "/contact", t0), form("A", "contact-form", t0+minute), form("A", "contact-form", t0+2*minute),
		pv("B", "B", "/contact", t0), form("B", "", t0+minute), // a form without id and name is no event
	)
	p := winParams(t, "7d", "prev")
	g := mustGoal(t, db, Goal{Name: "Asked", Kind: "event", Match: "contact-form"})
	f, err := CreateFunnel(db, "s", Funnel{Name: "F", WindowMs: day, Steps: []FunnelStep{{Kind: "page", Match: "/contact"}, {Kind: "event", Match: "contact-form"}}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	add := func(what string, err error, v ...any) {
		if err != nil {
			t.Fatal(what, err)
		}
		got = append(got, what+fmt.Sprint(v...))
	}
	cat, err := EventCatalogue(db, p)
	add("events ", err, len(cat))
	if len(cat) == 1 {
		add("row ", nil, cat[0].Name, " ", cat[0].Count, " ", cat[0].People)
	}
	d, err := EventDetail(db, p, "contact-form")
	add("detail ", err, d.Count, " ", d.People, " ", len(d.Latest))
	bd, err := Breakdown(db, p, "event", "", 10)
	add("overview ", err, len(bd))
	goals, err := GoalReport(db, p)
	add("goal ", err, goals[0].Conversions, " ", goals[0].Rate)
	fr, err := FunnelReport(db, p, f.ID)
	add("funnel ", err, fr.Steps[1].Reached)
	st, err := Stats(db, p)
	add("people ", err, st.EventPeople, " bounce ", st.Bounce)
	js, err := Journey(db, "s", "A", []Goal{g})
	add("journey ", err, len(js[0].Goals))
	now := p
	now.Now = time.UnixMilli(t0 + 3*minute)
	lv, err := Live(db, now) // two pageviews and the two submits with a name
	add("live ", err, len(lv.Stream), " ", lv.StreamTotal)
	p.Filters = map[string]string{"event": "contact-form"}
	add("filter ", nil, mustStats(t, db, p).Visitors)
	want := "[events 1 row contact-form 2 1 detail 2 1 2 overview 1 goal 2 0.5 funnel 1 people 1 bounce 0 journey 1 live 4 4 filter 1]"
	if fmt.Sprint(got) != want {
		t.Errorf("got  %v\nwant %s", got, want)
	}
}
