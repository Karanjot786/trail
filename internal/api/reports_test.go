package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trail/internal/query"
	"trail/internal/sites"
	"trail/internal/store"
)

// reportFixture serves site s with a few visits, a goal and a funnel.
func reportFixture(t *testing.T, paths ...string) (http.Handler, int64, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ts := time.Now().Add(-2 * time.Hour).UnixMilli()
	if len(paths) == 0 {
		paths = []string{"/", "/pricing"}
	}
	for i, p := range paths {
		st.Enqueue(store.Event{SiteID: "s", Type: "pageview", AnonID: fmt.Sprintf("a%d", i), SessionID: fmt.Sprintf("x%d", i),
			Path: p, Country: "IN", TS: ts + int64(i), Env: "production"})
	}
	st.Enqueue(store.Event{SiteID: "s", Type: "event", Name: "Signup", AnonID: "a0", SessionID: "x0", Path: "/", TS: ts + 100, Env: "production"})
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	reg, _ := sites.Open(st.DB())
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	g, err := query.CreateGoal(st.DB(), "s", query.Goal{Name: "Signup", Kind: "event", Match: "Signup"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := query.CreateFunnel(st.DB(), "s", query.Funnel{Name: "F", WindowMs: 86400000,
		Steps: []query.FunnelStep{{Kind: "page", Match: "/"}, {Kind: "event", Match: "Signup"}}})
	if err != nil {
		t.Fatal(err)
	}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	return New(st.DB(), reg, ist), g.ID, f.ID
}

func TestEveryReportRouteServes(t *testing.T) {
	h, goal, funnel := reportFixture(t)
	q := "site=s&range=7d"
	for _, c := range []struct {
		url  string
		into func() any
	}{
		{"/api/stats?" + q, func() any { return &query.StatsResult{} }},
		{"/api/stats?site=all&range=7d", func() any { return &query.StatsResult{} }},
		{"/api/series?metric=visitors&extras=1&" + q, func() any { return &query.SeriesResult{} }},
		{"/api/breakdown?dim=path&" + q, func() any { return &[]query.Row{} }},
		{"/api/sites/summary?site=all&range=7d", func() any { return &[]query.SiteSummary{} }},
		{"/api/changes?" + q, func() any { return &query.ChangesResult{} }},
		{"/api/heatmap?" + q, func() any { return &query.HeatmapResult{} }},
		{"/api/live?" + q, func() any { return &query.LiveResult{} }},
		{"/api/visitors?" + q, func() any { return &[]query.Person{} }},
		{"/api/sessions?" + q, func() any { return &[]query.SessionRow{} }},
		{"/api/journey?person=a0&" + q, func() any { return &[]query.JourneySession{} }},
		{"/api/acquisition?" + q, func() any { return &query.AcquisitionResult{} }},
		{"/api/campaigns?" + q, func() any { return &[]query.Campaign{} }},
		{"/api/ai-referrals?" + q, func() any { return &[]query.AIReferral{} }},
		{"/api/events?" + q, func() any { return &[]query.EventRow{} }},
		{"/api/events/detail?name=Signup&" + q, func() any { return &query.EventDetailResult{} }},
		{"/api/goals/report?" + q, func() any { return &[]query.GoalRow{} }},
		{fmt.Sprintf("/api/goals/%d/detail?%s", goal, q), func() any { return &query.GoalDetailResult{} }},
		{fmt.Sprintf("/api/paths?goal=%d&%s", goal, q), func() any { return &query.PathsReport{} }},
		{fmt.Sprintf("/api/funnels/%d/report?%s", funnel, q), func() any { return &query.FunnelReportResult{} }},
		{fmt.Sprintf("/api/funnels/%d/dropoff?step=1&%s", funnel, q), func() any { return &[]query.DropoffPerson{} }},
		{"/api/revenue?" + q, func() any { return &query.RevenueResult{} }},
		{"/api/revenue/breakdown?dim=source&" + q, func() any { return &[]query.RevenueRow{} }},
		{"/api/crawlers?" + q, func() any { return &query.CrawlersResult{} }},
		{"/api/notes?" + q, func() any { return &[]map[string]any{} }},
		{"/api/funnels?site=s", func() any { return &[]query.Funnel{} }},
	} {
		w := get(h, c.url)
		if w.Code == http.StatusNotImplemented {
			t.Logf("%s: query not implemented yet", c.url)
			continue
		}
		if w.Code != 200 {
			t.Errorf("%s: %d %s", c.url, w.Code, w.Body)
			continue
		}
		decodeStrict(t, w.Body.Bytes(), c.into())
	}
}

func TestExportCSVNeutralisesFormulas(t *testing.T) {
	h, _, _ := reportFixture(t, "=cmd|' /C calc'!A0", "+1", "@SUM(A1)", "/ok")
	w := get(h, "/api/breakdown?dim=path&site=s&range=7d&format=csv")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "key,visitors,pageviews,total") {
		t.Errorf("header row: %q", strings.SplitN(body, "\n", 2)[0])
	}
	for _, want := range []string{`'=cmd|' /C calc'!A0`, "'+1", "'@SUM(A1)", "/ok"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "=") || strings.HasPrefix(line, "+") || strings.HasPrefix(line, "@") || strings.HasPrefix(line, `"=`) {
			t.Errorf("formula cell left as is: %q", line)
		}
	}
	if neutralise("-5") != "'-5" || neutralise("\tx") != "'\tx" || neutralise("ok") != "ok" || neutralise("") != "" {
		t.Error("neutralise")
	}
}

// An export of more rows than one page of the list may have (1000) has all of them.
func TestExportHasEveryRow(t *testing.T) {
	paths := make([]string, 1100)
	for i := range paths {
		paths[i] = fmt.Sprintf("/p%d", i)
	}
	h, _, _ := reportFixture(t, paths...)
	for _, u := range []string{"/api/sessions?", "/api/visitors?", "/api/breakdown?dim=path&"} {
		w := get(h, u+"site=s&range=7d&format=csv")
		if n := strings.Count(w.Body.String(), "\n") - 1; w.Code != 200 || n != len(paths) {
			t.Errorf("%s: status %d, %d rows, want %d", u, w.Code, n, len(paths))
		}
	}
}

func TestExportFilename(t *testing.T) {
	h, _, _ := reportFixture(t)
	w := get(h, "/api/breakdown?dim=path&site=s&range=d:2026-11-12&format=json")
	if cd := w.Header().Get("Content-Disposition"); cd != `attachment; filename="trail-s-breakdown-2026-11-12-2026-11-12.json"` {
		t.Fatalf("disposition %q", cd)
	}
	var out map[string]json.RawMessage
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	for _, k := range []string{"site", "window", "tz", "filters", "rows"} {
		if _, ok := out[k]; !ok {
			t.Errorf("json export lacks %q: %s", k, w.Body)
		}
	}
	w = get(h, "/api/revenue/breakdown?dim=source&site=s&range=7d&format=csv")
	if w.Code == 200 && !strings.Contains(w.Header().Get("Content-Disposition"), "trail-s-revenue-breakdown-") {
		t.Errorf("nested report name: %q", w.Header().Get("Content-Disposition"))
	}
	if w := get(h, "/api/stats?site=s&format=csv"); w.Code != http.StatusBadRequest {
		t.Errorf("object export: %d", w.Code)
	}
	if w := get(h, "/api/breakdown?dim=path&site=s&format=xlsx"); w.Code != http.StatusBadRequest {
		t.Errorf("bad format: %d", w.Code)
	}
}

func TestFunnelReportUnknown404(t *testing.T) {
	h, _, funnel := reportFixture(t)
	for _, u := range []string{"/api/funnels/999/report?site=s", "/api/funnels/999/dropoff?site=s&step=1"} {
		if w := get(h, u); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", u, w.Code)
		}
	}
	if w := get(h, fmt.Sprintf("/api/funnels/%d/dropoff?site=s", funnel)); w.Code != http.StatusBadRequest {
		t.Errorf("dropoff without step: %d", w.Code)
	}
}

func TestDropoffTotalHeader(t *testing.T) {
	h, _, funnel := reportFixture(t)
	w := get(h, fmt.Sprintf("/api/funnels/%d/dropoff?site=s&step=1&range=7d", funnel))
	if w.Code == http.StatusNotImplemented {
		t.Skip("FunnelDropoff not implemented yet (B3)")
	}
	if w.Code != 200 || w.Header().Get("X-Total-Count") == "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	w = get(h, "/api/visitors?site=s&range=7d&limit=1")
	if w.Header().Get("X-Total-Count") != "2" {
		t.Errorf("visitors total %q", w.Header().Get("X-Total-Count"))
	}
}

func TestStatsBotRequestsNullWhenUnconfigured(t *testing.T) {
	h, _, _ := reportFixture(t)
	w := get(h, "/api/stats?site=s&range=7d")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"botRequests":null`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAgentsRoute(t *testing.T) {
	h, _, _ := reportFixture(t)
	w := get(h, "/api/agents?site=s&range=7d&actor=all")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var r query.AgentsResult
	decodeStrict(t, w.Body.Bytes(), &r)
	if r.Sessions != 0 || r.Agents == nil || r.Latest == nil || r.Conv == nil {
		t.Fatalf("%+v", r)
	}
	if w := get(h, "/api/agents?site=all&range=7d"); w.Code != http.StatusBadRequest {
		t.Fatalf("site=all: %d", w.Code)
	}
}

func TestAIVisibilityRoute(t *testing.T) {
	h, _, _ := reportFixture(t)
	w := get(h, "/api/ai-visibility?site=s&range=today")
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var r query.AIVisibilityResult
	decodeStrict(t, w.Body.Bytes(), &r)
	if len(r.Steps) != 5 || r.Steps[0].Status != "not_set_up" || r.Window.Key != "7d" {
		t.Fatalf("%+v", r)
	}
}

// v0.2.0 stored fields of any length. Such rows are still shown whole and can
// still be opened by name, now that new events are shortened (#61).
func TestLongStoredValuesStillDisplay(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "long.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg, _ := sites.Open(st.DB())
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	long := func(c string) string { return strings.Repeat(c, 20_000) }
	e := store.Event{SiteID: "s", Type: "pageview", AnonID: "a", SessionID: "x", UserID: long("u"), Path: "/" + long("p"), Route: "/" + long("p"),
		UTMSource: long("c"), TS: time.Now().Add(-time.Hour).UnixMilli(), Env: "production"}
	st.Enqueue(e)
	e.Type = "identify"
	st.Enqueue(e)
	e.Type, e.Name, e.Props = "event", long("n"), `{"plan":"`+long("v")+`"}`
	st.Enqueue(e)
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	h := New(st.DB(), reg, time.UTC)
	const q = "?site=s&range=7d"
	for u, want := range map[string]string{
		"/api/events" + q: long("n"),
		"/api/events/detail" + q + "&name=" + long("n"):         long("v"),
		"/api/breakdown" + q + "&dim=path":                      long("p"),
		"/api/visitors" + q:                                     long("u"),
		"/api/journey" + q + "&person=" + long("u"):             long("p"),
		"/api/sessions" + q:                                     long("p"),
		"/api/campaigns" + q:                                    long("c"),
		"/api/breakdown" + q + "&dim=path&f=path:/" + long("p"): long("p"),
	} {
		w := get(h, u)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%.60s: %d, %d bytes, value missing", u, w.Code, w.Body.Len())
		}
	}
}

// A site that sells in two currencies gets one currency on every route, named in the payload: the
// one most of its purchases use (#21). The site list, stats, the chart and goal detail agree.
func TestMoneyIsInTheSiteCurrency(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now()
	buy := func(anon string, amount int, cur string, ago time.Duration) {
		ts := now.Add(-ago).UnixMilli()
		st.Enqueue(store.Event{SiteID: "s", Type: "pageview", AnonID: anon, SessionID: anon + "1", Path: "/", TS: ts, Env: "production"})
		st.Enqueue(store.Event{SiteID: "s", Type: "event", Name: "Purchase", AnonID: anon, SessionID: anon + "1", Path: "/", TS: ts + 1000,
			Props: fmt.Sprintf(`{"amount":%d,"currency":%q}`, amount, cur), Env: "production"})
	}
	for i := range 3 {
		buy(fmt.Sprintf("old%d", i), 30, "USD", time.Duration(100+i)*24*time.Hour) // long before the range
	}
	buy("e1", 900, "EUR", 3*time.Hour)
	buy("e2", 900, "EUR", 2*time.Hour)
	buy("u1", 20, "USD", time.Hour)
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	reg, _ := sites.Open(st.DB())
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	g, err := query.CreateGoal(st.DB(), "s", query.Goal{Name: "Bought", Kind: "event", Match: "Purchase"})
	if err != nil {
		t.Fatal(err)
	}
	h := New(st.DB(), reg, time.UTC)
	into := func(url string, v any) {
		t.Helper()
		w := get(h, url)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", url, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
	}
	var list []query.Site
	into("/api/sites", &list)
	if len(list) != 1 || list[0].Features.Currency != "USD" {
		t.Fatalf("sites %+v, want currency USD", list)
	}
	var stats query.StatsResult
	into("/api/stats?site=s&range=7d", &stats)
	if stats.Currency != "USD" || stats.RevenueMinor != 2000 || stats.Purchases != 1 || stats.OtherCurrencyPurchases != 2 {
		t.Errorf("stats: %s %d in %d purchases, %d in other currencies; want USD 2000 in 1, 2 others",
			stats.Currency, stats.RevenueMinor, stats.Purchases, stats.OtherCurrencyPurchases)
	}
	var series query.SeriesResult
	into("/api/series?site=s&range=7d&metric=revenue", &series)
	sum := 0.0
	for _, p := range series.Points {
		if p.V != nil {
			sum += *p.V
		}
	}
	if series.Currency != "USD" || sum != 2000 {
		t.Errorf("series: %s %v, want USD 2000", series.Currency, sum)
	}
	var sess []query.SessionRow
	into("/api/sessions?site=s&range=7d", &sess)
	for _, s := range sess {
		if want := map[string]int64{"u11": 2000}[s.SessionID]; s.RevenueMinor != want {
			t.Errorf("session %s revenue %d, want %d", s.SessionID, s.RevenueMinor, want)
		}
	}
	var detail query.GoalDetailResult
	into(fmt.Sprintf("/api/goals/%d/detail?site=s&range=7d", g.ID), &detail)
	if detail.Currency != "USD" {
		t.Errorf("goal detail currency %q, want USD", detail.Currency)
	}
	var rev query.RevenueResult
	into("/api/revenue?site=s&range=7d", &rev)
	if rev.Currency != "USD" || rev.Cur.NetMinor != 2000 || rev.OtherCurrencyPurchases != 2 {
		t.Errorf("revenue: %s %d, %d others; want USD 2000, 2 others", rev.Currency, rev.Cur.NetMinor, rev.OtherCurrencyPurchases)
	}
}

// Today on /api/crawlers and /api/ai-visibility is the last 7 days so far, compared with the 7
// days before up to the same time of day (#22): the routes answer what range=7d answers. The
// comparison was 7 whole days, so flat crawler traffic read 10% down at 06:00.
func TestCrawlerTodayRouteComparesTheSameTimeOfDay(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 11, 20, 6, 0, 0, 0, time.UTC)
	for h := now.AddDate(0, 0, -20); h.Before(now.AddDate(0, 0, 1)); h = h.Add(time.Hour) { // 10 requests every hour
		if _, err := st.DB().Exec(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, n, last_ts) VALUES('s',?,'GPTBot','/',200,10,?)`,
			h.UnixMilli(), h.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	reg, _ := sites.Open(st.DB())
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	h := New(st.DB(), reg, time.UTC, WithClock(func() time.Time { return now }))
	into := func(url string, v any) {
		t.Helper()
		w := get(h, url)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", url, w.Code, w.Body)
		}
		decodeStrict(t, w.Body.Bytes(), v)
	}
	var today, week query.CrawlersResult
	into("/api/crawlers?site=s&range=today", &today)
	into("/api/crawlers?site=s&range=7d", &week)
	wantTo := time.Date(2026, 11, 13, 6, 0, 0, 0, time.UTC).UnixMilli()
	if today.PrevTotal == nil || today.Window.PrevTo == nil || *today.Window.PrevTo != wantTo || today.Total != 1510 || *today.PrevTotal != 1510 {
		t.Fatalf("today: %d vs %v, window %+v; want 1510 vs 1510 up to Nov 13 06:00", today.Total, today.PrevTotal, today.Window)
	}
	if week.Total != today.Total || *week.PrevTotal != *today.PrevTotal || *week.Window.PrevTo != wantTo {
		t.Errorf("7d: %d vs %d, today: %d vs %d", week.Total, *week.PrevTotal, today.Total, *today.PrevTotal)
	}
	if !strings.Contains(today.Window.Basis.Text, "up to 06:00") {
		t.Errorf("basis %q", today.Window.Basis.Text)
	}
	var vis query.AIVisibilityResult
	into("/api/ai-visibility?site=s&range=today", &vis)
	if s := vis.Steps[0]; s.Key != "crawled" || s.Value == nil || s.Prev == nil || *s.Value != 1510 || *s.Prev != 1510 || *vis.Window.PrevTo != wantTo {
		t.Errorf("ai visibility crawled %+v, window %+v", s, vis.Window)
	}
	// A day that has ended is compared with 7 whole days.
	var yesterday query.CrawlersResult
	into("/api/crawlers?site=s&range=yesterday", &yesterday)
	if yesterday.Total != 1680 || *yesterday.PrevTotal != 1680 || *yesterday.Window.PrevTo != yesterday.Window.From-1 {
		t.Errorf("yesterday: %d vs %d, window %+v", yesterday.Total, *yesterday.PrevTotal, yesterday.Window)
	}
}

// A negative number in a CSV is a number, not text (#286): spreadsheets left the refunds out of
// their sums. Text that starts like a formula is still neutralised.
func TestCSVKeepsNegativeNumbers(t *testing.T) {
	n := int64(-1900)
	_, rows, ok := table([]struct {
		Name   string   `json:"name"`
		Minor  int64    `json:"minor"`
		Rate   float64  `json:"rate"`
		Maybe  *int64   `json:"maybe"`
		Nested []string `json:"nested"`
	}{{"-1900", n, -0.5, &n, nil}, {"=1+1", 5, 1, nil, []string{"=x"}}})
	if !ok || fmt.Sprint(rows) != `[['-1900 -1900 -0.5 -1900 null] ['=1+1 5 1  ["=x"]]]` {
		t.Errorf("rows %v", rows)
	}
	s := testServer(t)
	if _, err := s.db.Exec(`INSERT INTO events(site_id, ts, type, name, anon_id, session_id, path, props, env) VALUES
('s',?,'pageview','','-A','x','/','','production'), ('s',?,'event','Purchase','-A','x','/','{"amount":-19,"currency":"USD"}','production')`,
		s.now().UnixMilli()-2000, s.now().UnixMilli()-1000); err != nil {
		t.Fatal(err)
	}
	h := s.routes()
	for _, u := range []string{"/api/sessions?site=s&format=csv", "/api/revenue/breakdown?site=s&dim=source&format=csv"} {
		if body := get(h, u).Body.String(); !strings.Contains(body, ",-1900,") && !strings.Contains(body, ",-1900\n") || strings.Contains(body, "'-1900") {
			t.Errorf("%s:\n%s", u, body)
		}
	}
	if body := get(h, "/api/sessions?site=s&format=csv").Body.String(); !strings.Contains(body, "'-A") {
		t.Errorf("a person id that starts with - is not neutralised:\n%s", body)
	}
}
