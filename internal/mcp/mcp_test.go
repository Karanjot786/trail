package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"trail/internal/auth"
	"trail/internal/query"
	"trail/internal/sites"
	"trail/internal/store"
)

var fixedNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func setup(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	h, db, _ := setupReg(t)
	return h, db
}

func setupReg(t *testing.T) (http.Handler, *sql.DB, *sites.Registry) {
	t.Helper()
	now = func() time.Time { return fixedNow }
	t.Cleanup(func() { now = time.Now })
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ts := fixedNow.UnixMilli()
	for i, anon := range []string{"A", "B", "C"} {
		st.Enqueue(store.Event{SiteID: "s", Type: "pageview", AnonID: anon, SessionID: anon + "1", Path: "/", TS: ts - int64(i+1)*3600_000, Env: "production"})
	}
	st.Enqueue(store.Event{SiteID: "other", Type: "pageview", AnonID: "Z", SessionID: "z", Path: "/", TS: ts - 1000, Env: "production"})
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	return New(st.DB(), reg, time.UTC), st.DB(), reg
}

func TestMCPListSitesIsLive(t *testing.T) {
	h, _, reg := setupReg(t)
	if _, err := reg.Add(sites.Site{ID: "new", Domain: "new.dev"}); err != nil {
		t.Fatal(err)
	}
	res := callTool(t, h, "list_sites", map[string]any{})
	if string(res.StructuredContent) != `[{"id":"new","domain":"new.dev"},{"id":"s","domain":"example.com"}]` {
		t.Errorf("list_sites %s", res.StructuredContent)
	}
	if res := callTool(t, h, "get_stats", map[string]any{"site": "new"}); res.IsError {
		t.Errorf("get_stats on a site added after start: %+v", res.Content)
	}
}

type rpcResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func rpc(t *testing.T, h http.Handler, method string, params any) (int, rpcResp) {
	t.Helper()
	return rpcAs(t, h, "", method, params)
}

// rpcAs is rpc from a client that names its protocol version, as the official SDKs do ("" = none).
func rpcAs(t *testing.T, h http.Handler, version, method string, params any) (int, rpcResp) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if version != "" {
		r.Header.Set("MCP-Protocol-Version", version)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out rpcResp
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode %q: %v", method, w.Body, err)
		}
	}
	return w.Code, out
}

type toolResult struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

func callTool(t *testing.T, h http.Handler, name string, args map[string]any) toolResult {
	t.Helper()
	code, out := rpc(t, h, "tools/call", map[string]any{"name": name, "arguments": args})
	if code != 200 || out.Error != nil {
		t.Fatalf("%s: status %d err %+v", name, code, out.Error)
	}
	var res toolResult
	if err := json.Unmarshal(out.Result, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestMCPInitialize(t *testing.T) {
	h, _ := setup(t)
	code, out := rpc(t, h, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "1"},
	})
	if code != 200 || out.Error != nil {
		t.Fatalf("status %d err %+v", code, out.Error)
	}
	var res struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		ServerInfo      struct{ Name string }      `json:"serverInfo"`
	}
	if err := json.Unmarshal(out.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.ProtocolVersion != "2025-06-18" {
		t.Errorf("protocolVersion %q, want echoed 2025-06-18", res.ProtocolVersion)
	}
	if _, ok := res.Capabilities["tools"]; !ok {
		t.Errorf("no tools capability: %s", out.Result)
	}
	if res.ServerInfo.Name != "trail" {
		t.Errorf("serverInfo %+v", res.ServerInfo)
	}
}

func TestMCPInitializedNotification202(t *testing.T) {
	h, _ := setup(t)
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
}

func TestToolsListed(t *testing.T) {
	h, _ := setup(t)
	code, out := rpc(t, h, "tools/list", map[string]any{})
	if code != 200 || out.Error != nil {
		t.Fatalf("status %d err %+v", code, out.Error)
	}
	var res struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(out.Result, &res); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, n := range strings.Fields(`list_sites get_stats get_series get_breakdown list_visitors get_sessions get_journey
		goal_report get_goal get_campaigns get_ai_referrals list_events get_event list_funnels get_funnel get_funnel_dropoff
		get_revenue get_heatmap get_live what_changed get_crawlers get_ai_visibility get_agents list_notes add_note`) {
		want[n] = true
	}
	if len(res.Tools) != len(want) {
		t.Fatalf("%d tools, want %d", len(res.Tools), len(want))
	}
	for _, tl := range res.Tools {
		if !want[tl.Name] {
			t.Errorf("unexpected tool %q", tl.Name)
		}
		if tl.Name == "get_journey" && !strings.Contains(tl.Description, "oldest first") { // as query.Journey sorts (#274)
			t.Errorf("get_journey: %s", tl.Description)
		}
		if !strings.Contains(string(tl.InputSchema), `"object"`) {
			t.Errorf("%s: inputSchema %s", tl.Name, tl.InputSchema)
		}
	}
}

func TestMCPGetStats(t *testing.T) {
	h, db := setup(t)
	res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": "24h"})
	if res.IsError {
		t.Fatalf("isError: %+v", res.Content)
	}
	var got struct{ Visitors int }
	if err := json.Unmarshal(res.StructuredContent, &got); err != nil {
		t.Fatal(err)
	}
	want, err := query.Stats(db, query.Params{Site: "s", Env: "production", TZ: time.UTC,
		From: fixedNow.Add(-24 * time.Hour).UnixMilli(), To: fixedNow.UnixMilli(), Filters: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Visitors != want.Visitors || got.Visitors != 3 {
		t.Fatalf("visitors %d, query.Stats %d, want 3", got.Visitors, want.Visitors)
	}
	if len(res.Content) != 1 || res.Content[0].Type != "text" || !strings.Contains(res.Content[0].Text, `"visitors":3`) {
		t.Fatalf("content %+v", res.Content)
	}
}

func TestMCPCustomRange(t *testing.T) {
	h, _ := setup(t)
	ts := fixedNow.UnixMilli()
	res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": map[string]any{"from": ts - 90*60_000, "to": ts}})
	var got struct{ Visitors int }
	_ = json.Unmarshal(res.StructuredContent, &got)
	if res.IsError || got.Visitors != 1 {
		t.Fatalf("visitors %d isError %v %+v", got.Visitors, res.IsError, res.Content)
	}
}

func TestMCPOtherTools(t *testing.T) {
	h, _ := setup(t)
	for name, args := range map[string]map[string]any{
		"list_sites":    {},
		"get_series":    {"site": "s", "metric": "visitors"},
		"get_breakdown": {"site": "s", "dim": "path", "limit": 5},
		"list_visitors": {"site": "s", "range": "30d"},
		"get_journey":   {"site": "s", "person": "A"},
	} {
		res := callTool(t, h, name, args)
		if res.IsError || len(res.StructuredContent) == 0 || string(res.StructuredContent) == "null" {
			t.Errorf("%s: isError %v structured %s content %+v", name, res.IsError, res.StructuredContent, res.Content)
		}
	}
	res := callTool(t, h, "list_sites", map[string]any{})
	if string(res.StructuredContent) != `[{"id":"s","domain":"example.com"}]` {
		t.Errorf("list_sites %s", res.StructuredContent)
	}
}

// A list longer than one answer can be read on.
func TestMCPListsHaveAnOffset(t *testing.T) {
	h, db := setup(t)
	f, err := query.CreateFunnel(db, "s", query.Funnel{Name: "F", WindowMs: 86400000,
		Steps: []query.FunnelStep{{Kind: "page", Match: "/"}, {Kind: "page", Match: "/never"}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]map[string]any{
		"list_visitors": {}, "get_sessions": {}, "get_funnel_dropoff": {"id": f.ID, "step": 1},
	} {
		args["site"], args["offset"] = "s", 2
		res := callTool(t, h, name, args)
		var rows []struct{ Person string }
		if err := json.Unmarshal(res.StructuredContent, &rows); err != nil || len(rows) != 1 || rows[0].Person != "C" {
			t.Errorf("%s from the third row: %s %+v", name, res.StructuredContent, res.Content)
		}
	}
}

// An assistant that mistypes an event must not read zeros.
func TestMCPUnknownEventIsNotFound(t *testing.T) {
	h, _ := setup(t)
	res := callTool(t, h, "get_event", map[string]any{"site": "s", "name": "nope"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "not found") {
		t.Errorf("get_event nope: %+v", res)
	}
}

func TestMCPStatsHaveCrawlerRequests(t *testing.T) {
	h, db := setup(t)
	ts := fixedNow.UnixMilli() - 3600_000
	if _, err := db.Exec(`INSERT INTO crawl_hits(site_id, hour, bot, path, status, n, last_ts) VALUES('s',?,'GPTBot','/',2,5,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	var got struct{ BotRequests *int }
	res := callTool(t, h, "get_stats", map[string]any{"site": "s"})
	if err := json.Unmarshal(res.StructuredContent, &got); err != nil || got.BotRequests == nil || *got.BotRequests != 5 {
		t.Errorf("get_stats: %s", res.StructuredContent)
	}
}

func TestMCPUnknownSiteIsError(t *testing.T) {
	h, _ := setup(t)
	// "other" has data in the DB but is not a configured site.
	for _, name := range []string{"get_stats", "get_series", "get_breakdown", "list_visitors", "get_journey", "goal_report"} {
		res := callTool(t, h, name, map[string]any{"site": "other", "metric": "visitors", "dim": "path", "person": "Z"})
		if !res.IsError || strings.Contains(string(res.StructuredContent), "visitors") {
			t.Errorf("%s: want isError, got %+v", name, res)
		}
	}
}

func TestMCPBadRange(t *testing.T) {
	h, _ := setup(t)
	ts := fixedNow.UnixMilli()
	for _, rng := range []any{"1y", "", 7, map[string]any{"from": ts, "to": ts - 1}, map[string]any{"from": 0}, map[string]any{"from": 0, "to": ts}} {
		res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": rng})
		if !res.IsError {
			t.Errorf("range %v: want isError", rng)
		}
	}
	for _, args := range []map[string]any{
		{"site": "s", "env": "staging"},
		{"site": "s", "filters": map[string]any{"password": "x"}},
	} {
		for _, tool := range []string{"get_stats", "get_crawlers", "get_agents", "get_ai_visibility", "list_notes"} { // the reports of #272 too
			if res := callTool(t, h, tool, args); !res.IsError {
				t.Errorf("%s %v: want isError", tool, args)
			}
		}
	}
	res := callTool(t, h, "get_crawlers", map[string]any{"site": "s", "filters": map[string]any{"path": "/", "country": "ZZ"}})
	if !strings.Contains(string(res.StructuredContent), `"ignoredFilters":["country"]`) {
		t.Errorf("get_crawlers by country: %s", res.StructuredContent)
	}
	if res := callTool(t, h, "get_breakdown", map[string]any{"site": "s", "dim": "1;drop"}); !res.IsError {
		t.Error("bad dim: want isError")
	}
}

func TestMCPNeedsToken(t *testing.T) {
	h, _ := setup(t)
	a := auth.New("pw", []byte("0123456789abcdef0123456789abcdef"))
	toks, err := auth.ParseTokens("ci:read-token-aaaaaaaaaaaaaaaaaaaa:read")
	if err != nil {
		t.Fatal(err)
	}
	a.SetTokens(toks)
	guarded := a.API(h)
	if code, _ := rpc(t, guarded, "tools/list", map[string]any{}); code != http.StatusUnauthorized {
		t.Fatalf("no token: %d, want 401", code)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer read-token-aaaaaaaaaaaaaaaaaaaa")
	w := httptest.NewRecorder()
	guarded.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "get_stats") {
		t.Fatalf("read token: %d %s", w.Code, w.Body)
	}
}

func TestMCPGoalReport(t *testing.T) {
	h, db := setup(t)
	if _, err := query.CreateGoal(db, "s", query.Goal{Name: "Home", Kind: "page", Match: "/"}); err != nil {
		t.Fatal(err)
	}
	res := callTool(t, h, "goal_report", map[string]any{"site": "s", "range": "24h"})
	var rows []struct {
		Name     string
		Visitors int
		Rate     float64
	}
	if err := json.Unmarshal(res.StructuredContent, &rows); err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	if len(rows) != 1 || rows[0].Name != "Home" || rows[0].Visitors != 3 || rows[0].Rate != 1 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestMCPBadMetricText(t *testing.T) {
	h, _ := setup(t)
	res := callTool(t, h, "get_series", map[string]any{"site": "s", "metric": "zzz"})
	if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "unknown metric") {
		t.Fatalf("got %+v", res)
	}
}

// tokenCtx wraps h so every request carries tok, as auth.API does.
func tokenCtx(h http.Handler, tok auth.Token) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(auth.WithToken(r.Context(), tok)))
	})
}

func TestReadTokenCannotAddNote(t *testing.T) {
	h, db := setup(t)
	args := map[string]any{"site": "s", "label": "Deploy 42", "kind": "deploy"}
	if res := callTool(t, tokenCtx(h, auth.Token{ID: "r", Name: "r", Scope: "read"}), "add_note", args); !res.IsError {
		t.Fatalf("read token added a note: %+v", res)
	}
	res := callTool(t, tokenCtx(h, auth.Token{ID: "n", Name: "n", Scope: "notes"}), "add_note", args)
	if res.IsError || !strings.Contains(string(res.StructuredContent), `"label":"Deploy 42"`) {
		t.Fatalf("notes token: %+v", res)
	}
	for _, ts := range []int64{fixedNow.Unix(), 1e18} { // seconds, and a time far ahead (#287)
		bad := map[string]any{"site": "s", "label": "x", "ts": ts}
		if res := callTool(t, tokenCtx(h, auth.Token{ID: "n", Name: "n", Scope: "notes"}), "add_note", bad); !res.IsError || !strings.Contains(res.Content[0].Text, "milliseconds") {
			t.Errorf("ts %d: %+v", ts, res)
		}
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM notes`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d notes", n)
	}
	res = callTool(t, h, "list_notes", map[string]any{"site": "s", "range": "7d"})
	if !strings.Contains(string(res.StructuredContent), "Deploy 42") {
		t.Fatalf("list_notes %s", res.StructuredContent)
	}
}

func TestSiteScopedTokenListSites(t *testing.T) {
	h, _, reg := setupReg(t)
	if _, err := reg.Add(sites.Site{ID: "docs", Domain: "docs.dev"}); err != nil {
		t.Fatal(err)
	}
	scoped := tokenCtx(h, auth.Token{ID: "d", Name: "d", Scope: "read", Site: "docs"})
	res := callTool(t, scoped, "list_sites", map[string]any{})
	if string(res.StructuredContent) != `[{"id":"docs","domain":"docs.dev"}]` {
		t.Fatalf("list_sites %s", res.StructuredContent)
	}
	if res := callTool(t, scoped, "get_stats", map[string]any{"site": "s"}); !res.IsError {
		t.Fatal("scoped token read another site")
	}
	if res := callTool(t, scoped, "get_journey", map[string]any{"site": "s", "person": "A"}); !res.IsError {
		t.Fatal("scoped token read another site's journey")
	}
}

func TestWhatChangedTool(t *testing.T) {
	h, _ := setup(t)
	res := callTool(t, h, "what_changed", map[string]any{"site": "s", "range": "7d", "tz": "Asia/Kolkata"})
	if res.IsError {
		t.Fatalf("%+v", res.Content)
	}
	var got query.ChangesResult
	d := json.NewDecoder(strings.NewReader(string(res.StructuredContent)))
	d.DisallowUnknownFields()
	if err := d.Decode(&got); err != nil || got.Items == nil {
		t.Fatalf("shape %s: %v", res.StructuredContent, err)
	}
}

func TestNewRangeKeys(t *testing.T) {
	h, _ := setup(t)
	for _, r := range []string{"today", "mtd", "lastmonth", "d:2026-11-19", "c:2026-11-01~2026-11-20"} {
		if res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": r, "cmp": "none"}); res.IsError {
			t.Errorf("%s: %+v", r, res.Content)
		}
	}
	if res := callTool(t, h, "get_breakdown", map[string]any{"site": "s", "dim": "channel", "range": "7d"}); res.IsError {
		t.Errorf("channel dim: %+v", res.Content)
	}
}

// addAgents adds two AI agent sessions to site s (one verified) inside the last 24 h.
func addAgents(t *testing.T, db *sql.DB) {
	t.Helper()
	ts := fixedNow.UnixMilli() - 2*3600_000
	for i, via := range []string{"sig", "ua"} {
		sid := "ag" + via
		if _, err := db.Exec(`INSERT INTO events(site_id, ts, type, anon_id, session_id, path, env, is_bot, agent, agent_via)
VALUES('s',?,'pageview',?,?,'/pricing','production',1,'chatgpt-agent',?)`, ts+int64(i), sid, sid, via); err != nil {
			t.Fatal(err)
		}
	}
}

// toolEquals calls name and checks its structured result equals want's JSON.
func toolEquals(t *testing.T, h http.Handler, name string, args map[string]any, want any) {
	t.Helper()
	res := callTool(t, h, name, args)
	if res.IsError {
		t.Fatalf("%s isError: %+v", name, res.Content)
	}
	b, _ := json.Marshal(want)
	var got, exp any
	_ = json.Unmarshal(res.StructuredContent, &got)
	_ = json.Unmarshal(b, &exp)
	gb, _ := json.Marshal(got)
	eb, _ := json.Marshal(exp)
	if string(gb) != string(eb) {
		t.Fatalf("%s:\n got %s\nwant %s", name, gb, eb)
	}
}

func mcpParams(t *testing.T, db *sql.DB, key string) query.Params {
	t.Helper()
	ds, err := query.DataStart(db, "s")
	if err != nil {
		t.Fatal(err)
	}
	w, err := query.ResolveWindow(key, "prev", fixedNow, time.UTC, ds)
	if err != nil {
		t.Fatal(err)
	}
	return query.Params{Site: "s", Env: "production", TZ: time.UTC, Now: fixedNow, From: w.From, To: w.To, Win: w,
		Filters: map[string]string{}, Limit: 100}
}

func TestGetAgentsTool(t *testing.T) {
	h, db := setup(t)
	addAgents(t, db)
	want, err := query.Agents(db, mcpParams(t, db, "7d"))
	if err != nil || want.Sessions != 2 || want.VerifiedSessions != 1 {
		t.Fatalf("query %+v %v", want, err)
	}
	toolEquals(t, h, "get_agents", map[string]any{"site": "s", "range": "7d"}, want)
}

func TestGetAIVisibilityTool(t *testing.T) {
	h, db := setup(t)
	want, err := query.AIVisibility(db, mcpParams(t, db, "30d"))
	if err != nil {
		t.Fatal(err)
	}
	toolEquals(t, h, "get_ai_visibility", map[string]any{"site": "s"}, want)
}

func TestScopeActorAll(t *testing.T) {
	h, db := setup(t)
	addAgents(t, db)
	stats := func(args map[string]any) query.StatsResult {
		res := callTool(t, h, "get_stats", args)
		if res.IsError {
			t.Fatalf("isError %+v", res.Content)
		}
		var st query.StatsResult
		if err := json.Unmarshal(res.StructuredContent, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	human := stats(map[string]any{"site": "s", "range": "7d"})
	all := stats(map[string]any{"site": "s", "range": "7d", "actor": "all"})
	if human.AgentSessions != 2 || all.Sessions-human.Sessions != human.AgentSessions {
		t.Fatalf("human %d sessions (%d agent), all %d", human.Sessions, human.AgentSessions, all.Sessions)
	}
	if res := callTool(t, h, "get_stats", map[string]any{"site": "s", "actor": "bot"}); !res.IsError {
		t.Fatal("actor=bot accepted")
	}
}

func TestMCP24hComparesPrevious24h(t *testing.T) {
	h, db := setup(t)
	if _, err := db.Exec(`INSERT INTO events(site_id,ts,type,anon_id,session_id,path,env) VALUES('s',?,'pageview','P','p1','/','production')`,
		fixedNow.UnixMilli()-47*3600_000); err != nil { // the site has data for the whole earlier day
		t.Fatal(err)
	}
	res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": "24h"})
	var st struct {
		Prev *struct{ Visitors int } `json:"prev"`
	}
	if err := json.Unmarshal(res.StructuredContent, &st); err != nil || st.Prev == nil || st.Prev.Visitors != 1 {
		t.Fatalf("prev %+v err %v: %s", st.Prev, err, res.StructuredContent)
	}
	res = callTool(t, h, "get_series", map[string]any{"site": "s", "range": "24h", "metric": "visitors"})
	var se struct{ Bucket string }
	if err := json.Unmarshal(res.StructuredContent, &se); err != nil || se.Bucket != "hour" {
		t.Fatalf("series %s", res.StructuredContent)
	}
}

func TestMCPClampsToFirstEvent(t *testing.T) {
	h, _ := setup(t)
	res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": "30d"})
	var st struct {
		Window struct {
			Clamped bool
			Basis   struct{ None bool }
		}
	}
	if err := json.Unmarshal(res.StructuredContent, &st); err != nil || !st.Window.Clamped || !st.Window.Basis.None {
		t.Fatalf("window not clamped: %s", res.StructuredContent)
	}
	wc := callTool(t, h, "what_changed", map[string]any{"site": "s", "range": "30d"})
	if strings.Contains(string(wc.StructuredContent), `"kind":"source"`) {
		t.Errorf("what_changed reports sources on a new site: %s", wc.StructuredContent)
	}
}

func TestMCPBadTZ(t *testing.T) {
	h, _ := setup(t)
	res := callTool(t, h, "get_stats", map[string]any{"site": "s", "tz": "Mars/Base"})
	if !res.IsError {
		t.Fatalf("bad tz accepted: %+v", res.Content)
	}
	if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "bad tz") {
		t.Fatalf("content %+v", res.Content)
	}
	if res := callTool(t, h, "get_stats", map[string]any{"site": "s", "tz": "Asia/Calcutta"}); res.IsError {
		t.Fatalf("alias rejected: %+v", res.Content)
	}
}

// The MCP call of the bug report: a day that has no midnight in the caller's zone used to keep
// the tool running for ever (#19).
func TestMCPDayWithoutMidnightAnswers(t *testing.T) {
	if _, err := time.LoadLocation("Atlantic/Azores"); err != nil {
		t.Skip("no tzdata")
	}
	h, _ := setup(t)
	done := make(chan toolResult, 2)
	go func() {
		done <- callTool(t, h, "get_breakdown", map[string]any{"site": "s", "dim": "path", "range": "d:2026-03-29", "tz": "Atlantic/Azores"})
		done <- callTool(t, h, "get_series", map[string]any{"site": "s", "metric": "visitors", "range": "c:2026-09-01~2026-09-10", "tz": "America/Santiago"})
	}()
	for range 2 {
		select {
		case res := <-done:
			if res.IsError {
				t.Errorf("tool error: %+v", res.Content)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("no answer after 20 s")
		}
	}
}

// A tool call whose client goes away while the tool runs stops instead of computing the report
// (#254). The SDK gives tools a context that outlives the HTTP request, so the test looks at what
// the tool does after the request ends: the clock hook, which every report tool calls first,
// cancels the request, gives the cancellation a moment to arrive and takes the events table
// away. A tool that reads on fails with "no such table" in the log; a tool that stops with its
// caller reads nothing.
func TestMCPToolsStopWhenTheClientHasGone(t *testing.T) {
	call := func(h http.Handler, ctx context.Context, name string, args map[string]any) string {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body))).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	for name, args := range map[string]map[string]any{
		"get_stats":     {"site": "s"},
		"get_series":    {"site": "s", "metric": "visitors"},
		"get_breakdown": {"site": "s", "dim": "source"},
		"get_sessions":  {"site": "s"},
		"list_visitors": {"site": "s"},
		"get_revenue":   {"site": "s"},
		"what_changed":  {"site": "s", "range": "7d"},
	} {
		h, db := setup(t)
		if body := call(h, context.Background(), name, args); !strings.Contains(body, `"structuredContent"`) {
			t.Errorf("%s: %s", name, body)
		}
		var logs syncBuffer
		log.SetOutput(&logs)
		ctx, cancel := context.WithCancel(context.Background())
		ran := make(chan struct{})
		now = func() time.Time {
			cancel()
			time.Sleep(200 * time.Millisecond)
			if _, err := db.Exec(`ALTER TABLE events RENAME TO events_gone`); err != nil {
				t.Error(err)
			}
			close(ran)
			return fixedNow
		}
		body := call(h, ctx, name, args)
		select {
		case <-ran:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the tool did not start", name)
		}
		// The handler waits for the tool, so the log is complete; the short wait is only a margin.
		for i := 0; i < 20 && !strings.Contains(logs.String(), "no such table"); i++ {
			time.Sleep(5 * time.Millisecond)
		}
		log.SetOutput(os.Stderr)
		now = func() time.Time { return fixedNow }
		if strings.Contains(body, `"structuredContent"`) {
			t.Errorf("%s answered a client that had gone: %.200s", name, body)
		}
		if logs.String() != "" {
			t.Errorf("%s went on reading after its client had gone:\n%s", name, logs.String())
		}
	}
}

// syncBuffer is a log sink that a test and a tool still running in the background can share.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A report tool that runs out of time answers an error that says so (#253); it used to run past
// the server's write timeout and the client got no answer at all.
func TestMCPSlowToolSaysWhy(t *testing.T) {
	_, db, reg := setupReg(t)
	h := New(db, reg, time.UTC, WithReportTimeout(time.Nanosecond))
	var logs syncBuffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	for name, args := range map[string]map[string]any{
		"get_stats":     {"site": "s"},
		"get_breakdown": {"site": "s", "dim": "source"},
		"get_sessions":  {"site": "s"},
		"get_journey":   {"site": "s", "person": "A"},
		"list_funnels":  {"site": "s"},
	} {
		res := callTool(t, h, name, args)
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "took longer than 1ns and was stopped") {
			t.Errorf("%s: %+v, want an error that says the report took too long", name, res)
		}
	}
	if strings.Contains(logs.String(), "query failed") || strings.Contains(logs.String(), "mcp: query:") || !strings.Contains(logs.String(), "mcp: report stopped after 1ns") {
		t.Errorf("log:\n%s", logs.String())
	}
	if DefaultReportTimeout >= 30*time.Second {
		t.Errorf("the default limit %v does not fit under the server's 30 s write timeout", DefaultReportTimeout)
	}
}

// MCP report tools wait at the gate the dashboard uses (#252): with every turn taken a tool
// says the server is busy when its time is up, and a tool that is not a report answers.
func TestMCPToolsWaitTheirTurn(t *testing.T) {
	_, db, reg := setupReg(t)
	g := query.NewGate(1, 60*time.Millisecond)
	release, err := g.Enter(context.Background(), "s", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	h := New(db, reg, time.UTC, WithReportGate(g))
	var logs syncBuffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	for name, args := range map[string]map[string]any{
		"get_stats":   {"site": "s"},
		"get_journey": {"site": "s", "person": "A"},
	} {
		res := callTool(t, h, name, args)
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "busy with other reports") {
			t.Errorf("%s with no turn: %+v", name, res)
		}
	}
	// A lookup of a few rows needs no turn.
	for name, args := range map[string]map[string]any{"list_sites": {}, "list_funnels": {"site": "s"}, "list_notes": {"site": "s"}} {
		if res := callTool(t, h, name, args); res.IsError {
			t.Errorf("%s is not a report: %+v", name, res.Content)
		}
	}
	if !strings.Contains(logs.String(), "mcp: no turn after 60ms") {
		t.Errorf("log:\n%s", logs.String())
	}
	release()
	if res := callTool(t, h, "get_stats", map[string]any{"site": "s"}); res.IsError {
		t.Errorf("get_stats after the turn was given back: %+v", res.Content)
	}
}

// get_stats names the currency of its revenue and counts the purchases it left out, and a revenue
// series names it too (#21): a reader of the tool result must not guess what the number is in.
func TestMCPMoneyNamesItsCurrency(t *testing.T) {
	h, db := setup(t)
	ts := fixedNow.UnixMilli()
	for i, c := range []string{"USD", "USD", "USD", "EUR"} {
		when := ts - 100*24*3600_000 // long before the range
		if i >= 2 {
			when = ts - 3600_000
		}
		if _, err := db.Exec(`INSERT INTO events(site_id, ts, type, name, anon_id, session_id, path, props, env)
VALUES('s', ?, 'event', 'Purchase', 'A', 'A1', '/', ?, 'production')`, when, `{"amount":10,"currency":"`+c+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	var st query.StatsResult
	res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": "7d"})
	if err := json.Unmarshal(res.StructuredContent, &st); err != nil || res.IsError {
		t.Fatalf("get_stats: %v %+v", err, res.Content)
	}
	if st.Currency != "USD" || st.RevenueMinor != 1000 || st.Purchases != 1 || st.OtherCurrencyPurchases != 1 {
		t.Errorf("get_stats: %s %d in %d purchases, %d others; want USD 1000 in 1, 1 other", st.Currency, st.RevenueMinor, st.Purchases, st.OtherCurrencyPurchases)
	}
	var se query.SeriesResult
	res = callTool(t, h, "get_series", map[string]any{"site": "s", "range": "7d", "metric": "revenue"})
	if err := json.Unmarshal(res.StructuredContent, &se); err != nil || res.IsError {
		t.Fatalf("get_series: %v %+v", err, res.Content)
	}
	if se.Currency != "USD" {
		t.Errorf("get_series currency %q, want USD", se.Currency)
	}
}

// everyTool is one valid call of each read tool, on a site with a goal (id 1) and a funnel (id 1).
var everyTool = map[string]map[string]any{
	"list_sites": {}, "get_stats": {"site": "s"}, "get_series": {"site": "s", "metric": "visitors"},
	"get_breakdown": {"site": "s", "dim": "path"}, "list_visitors": {"site": "s"}, "get_sessions": {"site": "s"},
	"get_journey": {"site": "s", "person": "A"}, "goal_report": {"site": "s"}, "get_goal": {"site": "s", "id": 1},
	"get_campaigns": {"site": "s"}, "get_ai_referrals": {"site": "s"}, "list_events": {"site": "s"},
	"get_event": {"site": "s", "name": "Outbound link"}, "list_funnels": {"site": "s"}, "get_funnel": {"site": "s", "id": 1},
	"get_funnel_dropoff": {"site": "s", "id": 1, "step": 1}, "get_revenue": {"site": "s"}, "get_heatmap": {"site": "s"},
	"get_live": {"site": "s"}, "what_changed": {"site": "s"}, "get_crawlers": {"site": "s"},
	"get_ai_visibility": {"site": "s"}, "get_agents": {"site": "s"}, "list_notes": {"site": "s"},
}

// Protocol versions 2025-06-18 and 2025-11-25 define structuredContent as an object, and the
// official TypeScript and Python clients refuse the whole answer when it is a list (#266). Those
// clients get a list as text only. A client that names no version (a script) or a later one keeps
// the list in both places.
func TestMCPStructuredContentFitsTheClient(t *testing.T) {
	h, db := setup(t)
	if _, err := query.CreateGoal(db, "s", query.Goal{Name: "Home", Kind: "page", Match: "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := query.CreateFunnel(db, "s", query.Funnel{Name: "F", WindowMs: 3600_000,
		Steps: []query.FunnelStep{{Kind: "page", Match: "/"}, {Kind: "page", Match: "/x"}}}); err != nil {
		t.Fatal(err)
	}
	call := func(version, name string) toolResult {
		code, out := rpcAs(t, h, version, "tools/call", map[string]any{"name": name, "arguments": everyTool[name]})
		var res toolResult
		if code != 200 || out.Error != nil || json.Unmarshal(out.Result, &res) != nil || res.IsError || len(res.Content) != 1 {
			t.Fatalf("%s as %q: %d %s", name, version, code, out.Result)
		}
		return res
	}
	lists := 0
	for name := range everyTool {
		script := call("", name)
		if string(script.StructuredContent) != script.Content[0].Text {
			t.Errorf("%s for a script: structured %s, text %s", name, script.StructuredContent, script.Content[0].Text)
		}
		isList := strings.HasPrefix(script.Content[0].Text, "[")
		if isList {
			lists++
		}
		for _, v := range []string{"2025-06-18", "2025-11-25"} {
			res := call(v, name)
			if res.Content[0].Text == "" || strings.HasPrefix(res.Content[0].Text, "[") != isList {
				t.Errorf("%s as %s: text %q", name, v, res.Content[0].Text)
			}
			if isList && res.StructuredContent != nil {
				t.Errorf("%s as %s: structuredContent %.60s, want none for a list", name, v, res.StructuredContent)
			}
			if !isList && !strings.HasPrefix(string(res.StructuredContent), "{") {
				t.Errorf("%s as %s: structuredContent %.60s, want the object", name, v, res.StructuredContent)
			}
		}
	}
	if lists != 12 {
		t.Errorf("%d tools answer with a list, want 12", lists)
	}
}

// A client of protocol version 2026-07-28, which allows any JSON value, gets lists as before.
func TestMCPListsForANewClient(t *testing.T) {
	h, _ := setup(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if v := cs.InitializeResult().ProtocolVersion; v < "2026-07-28" {
		t.Skipf("the SDK negotiated %s", v)
	}
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "list_sites", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := res.StructuredContent.([]any); !ok || len(l) != 1 {
		t.Errorf("structuredContent %#v, want the list", res.StructuredContent)
	}
}

// One POST is one message: a JSON-RPC batch ran hundreds of reports for one unit of the rate
// limit (#270).
func TestMCPRefusesABatch(t *testing.T) {
	h, db := setup(t)
	h = tokenCtx(h, auth.Token{ID: "n", Name: "n", Scope: "notes"})
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	note := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_note","arguments":{"site":"s","label":"x"}}}`
	for _, body := range []string{"[" + note + "]", " \r\n\t[" + note + "," + strings.Replace(note, `"id":1`, `"id":2`, 1) + "]", "[]"} {
		if w := post(body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "one JSON-RPC message") {
			t.Errorf("%.20q: %d %s", body, w.Code, w.Body)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM notes`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a refused batch wrote %d notes (%v)", n, err)
	}
	if w := post(" \n" + note); w.Code != 200 || !strings.Contains(w.Body.String(), `"label"`) {
		t.Errorf("a single message after white space: %d %s", w.Code, w.Body)
	}
	for _, body := range []string{strings.Repeat(" ", maxBody+1) + "[", note + strings.Repeat(" ", maxBody)} {
		if w := post(body); w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%d bytes: %d, want 413", len(body), w.Code)
		}
	}
	if w := post(""); w.Code != http.StatusBadRequest {
		t.Errorf("empty body: %d", w.Code)
	}
}

// A comparison that cannot be made as asked, and times that are not in milliseconds, are errors
// that say why (#271, #279, #287). The tool used to compare with another period without a word, and
// to answer a range in seconds with zeros of 1970.
func TestMCPRefusesWhatItWouldMisread(t *testing.T) {
	h, _ := setup(t)
	sec := float64(fixedNow.Unix())
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"range": "7d", "cmp": "c:2026-11-21"}, "on or before 2026-11-20"}, // the data starts today, so 7d is one day
		{map[string]any{"range": "24h", "cmp": "c:2026-11-20"}, "must end before the range begins"},
		{map[string]any{"cmp": "bogus"}, `bad cmp "bogus"`},
		{map[string]any{"cmp": "c:bogus"}, "bad cmp"},
		{map[string]any{"range": "7days"}, `bad range "7days"`},
		{map[string]any{"range": map[string]any{"from": sec - 3600, "to": sec}}, "milliseconds"},
		{map[string]any{"range": map[string]any{"from": sec * 1e6, "to": sec * 1e6}}, "milliseconds"},
		{map[string]any{"range": map[string]any{"from": 1e30, "to": 1e30}}, "milliseconds"},
		{map[string]any{"range": map[string]any{"from": -1e30, "to": sec * 1000}}, "bad range"},
	} {
		c.args["site"] = "s"
		res := callTool(t, h, "get_stats", c.args)
		if !res.IsError || !strings.Contains(res.Content[0].Text, c.want) {
			t.Errorf("%v: %+v, want an error with %q", c.args, res.Content, c.want)
		}
	}
	for _, cmp := range []string{"prev", "none", "c:2026-11-01"} {
		if res := callTool(t, h, "get_stats", map[string]any{"site": "s", "range": "7d", "cmp": cmp}); res.IsError {
			t.Errorf("cmp %s: %+v", cmp, res.Content)
		}
	}
}

// limit works as in the read API (#278): above 1000 it is 1000, however large; below 0 it is an
// error. 0 is what a client sends that fills in every argument, and means the default.
func TestMCPLimit(t *testing.T) {
	h, _ := setup(t)
	for limit, rows := range map[any]int{1: 1, 2: 2, 0: 3, 5000: 3, 1e9: 3, 1e30: 3} {
		res := callTool(t, h, "list_visitors", map[string]any{"site": "s", "limit": limit})
		var got []any
		if err := json.Unmarshal([]byte(res.Content[0].Text), &got); err != nil || res.IsError || len(got) != rows {
			t.Errorf("limit %v: %.200s, want %d rows", limit, res.Content[0].Text, rows)
		}
	}
	for _, tool := range []string{"list_visitors", "get_sessions", "get_breakdown"} {
		args := map[string]any{"site": "s", "limit": -3}
		if tool == "get_breakdown" {
			args["dim"] = "path"
		}
		res := callTool(t, h, tool, args)
		if !res.IsError || !strings.Contains(res.Content[0].Text, "limit must be") {
			t.Errorf("%s, limit -3: %+v", tool, res.Content)
		}
	}
	_, out := rpc(t, h, "tools/list", map[string]any{})
	if n := strings.Count(string(out.Result), `"limit":{"type":"integer"`); n != 5 {
		t.Errorf("%d limits are declared as integers, want 5: %s", n, out.Result)
	}
}

// An empty event name is told as such, and is no failed query in the log (#282).
func TestMCPGetEventNeedsAName(t *testing.T) {
	h, _ := setup(t)
	var logs syncBuffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	res := callTool(t, h, "get_event", map[string]any{"site": "s", "name": ""})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "name is required") || logs.String() != "" {
		t.Errorf("%+v, log %q", res.Content, logs.String())
	}
}

// get_campaigns and get_funnel_dropoff take a limit like the other lists (#293): they stopped at
// 100 rows, did not say so, and there was no way to get the rest.
func TestMCPCampaignsAndDropoffLimit(t *testing.T) {
	h, db := setup(t)
	for i := range 120 {
		if _, err := db.Exec(`INSERT INTO events(site_id, ts, type, anon_id, session_id, path, utm_source, utm_campaign, env)
VALUES('s',?,'pageview',?,?,'/start','mail',?,'production')`, fixedNow.UnixMilli()-1000, fmt.Sprint("c", i), fmt.Sprint("c", i), fmt.Sprint("camp", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := query.CreateFunnel(db, "s", query.Funnel{Name: "F", WindowMs: 3600_000,
		Steps: []query.FunnelStep{{Kind: "page", Match: "/start"}, {Kind: "page", Match: "/x"}}}); err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]map[string]any{"get_campaigns": {"site": "s"}, "get_funnel_dropoff": {"site": "s", "id": 1, "step": 1}} {
		for limit, want := range map[int]int{0: 100, 5: 5, 1000: 120} {
			args["limit"] = limit
			res := callTool(t, h, tool, args)
			var rows []any
			if err := json.Unmarshal(res.StructuredContent, &rows); err != nil || res.IsError || len(rows) != want {
				t.Errorf("%s limit %d: %d rows, want %d (%v)", tool, limit, len(rows), want, res.IsError)
			}
		}
	}
}
