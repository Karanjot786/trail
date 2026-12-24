// Package mcp serves Trail's reports as Model Context Protocol tools over
// streamable HTTP. Callers must wrap the handler in auth.API: every tool is
// read-only except add_note, which needs a notes or write token.
package mcp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"trail/internal/auth"
	"trail/internal/meta"
	"trail/internal/query"
	"trail/internal/sites"
)

// maxBody caps a JSON-RPC request; tool arguments are tiny.
const maxBody = 64 << 10

var now = time.Now // replaced in tests

type site struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
}

type server struct {
	db      *sql.DB
	sites   *sites.Registry
	tz      *time.Location
	timeout time.Duration // how long one report tool may run once its turn has come
	gate    *query.Gate   // how many reports run at once
}

// DefaultReportTimeout is how long a report tool may run before it is stopped and answers an
// error. It must stay below the HTTP server's write timeout (30 s in cmd/trail), after which no
// answer is sent at all.
const DefaultReportTimeout = 25 * time.Second

// sendTime is what a call that had to wait gets to send its answer, on top of the longest it
// may wait and run.
const sendTime = 5 * time.Second

// Option configures New.
type Option func(*server)

// WithReportTimeout sets how long one report tool may run (DefaultReportTimeout when not given).
func WithReportTimeout(d time.Duration) Option { return func(s *server) { s.timeout = d } }

// WithReportGate sets the gate that bounds how many reports run at once. cmd/trail passes the
// gate the dashboard API and the share links use, so the bound holds for the process; without
// the option the handler has a gate of its own with query.DefaultSlots turns.
func WithReportGate(g *query.Gate) Option { return func(s *server) { s.gate = g } }

const (
	// moneyDoc says what a money number is in. A site has one currency (query.SiteCurrency).
	moneyDoc = "Money is in hundredths of the main unit (cents, and also for currencies without cents: 500 yen is 50000) of the site's one currency, named in currency: the currency most of its purchases use. Purchases in other currencies are counted in otherCurrencyPurchases and never added in."
	dailyDoc = "Crawler data is daily, so a range of one day is widened to the 7 days that end on it: window has the days that were counted. A crawler request has a page but no country, device or environment: of the filters only path applies to it, and ignoredFilters lists the others."
	dimDoc   = "one of path, route, host, entry, exit, referrer, source, channel, ai_source, utm_source, utm_medium, utm_campaign, utm_term, utm_content, country, region, city, device, browser, os, event, goal, dow, hour"
)

// Scope is the argument set every report tool takes.
type Scope struct {
	Site    string            `json:"site" jsonschema:"site id from list_sites"`
	Range   any               `json:"range,omitempty" jsonschema:"today, yesterday, wtd, mtd, lastmonth, 7d, 30d (default), 90d, 12mo, d:YYYY-MM-DD, c:YYYY-MM-DD~YYYY-MM-DD; also 24h or {from,to} in unix ms"`
	Cmp     string            `json:"cmp,omitempty" jsonschema:"comparison: prev (default), none or c:YYYY-MM-DD (start day of a comparison of the same length; it must end by today, and before the range begins when range is 24h or {from,to})"`
	TZ      string            `json:"tz,omitempty" jsonschema:"IANA time zone for day boundaries, e.g. Europe/Berlin (default: the server's)"`
	Env     string            `json:"env,omitempty" jsonschema:"production (default), preview, development or all"`
	Filters map[string]string `json:"filters,omitempty" jsonschema:"dimension to exact value, e.g. {\"country\":\"IN\"}"`
	Actor   string            `json:"actor,omitempty" jsonschema:"human (default) or all: count AI browsing agents as visitors; no effect on crawlers, agents, live and notes"`
}

type (
	seriesIn struct {
		Scope
		Metric string `json:"metric" jsonschema:"visitors, pageviews, sessions, duration, bounce, conversion or revenue"`
	}
	breakdownIn struct {
		Scope
		Dim   string   `json:"dim" jsonschema:"one of path, route, host, entry, exit, referrer, source, channel, ai_source, utm_source, utm_medium, utm_campaign, utm_term, utm_content, country, region, city, device, browser, os, event, goal, dow, hour"`
		Limit rowLimit `json:"limit,omitempty" jsonschema:"max rows (default 100, at most 1000); as many rows as the limit means there may be more"`
	}
	visitorsIn struct {
		Scope
		page
		Q     string   `json:"q,omitempty" jsonschema:"search by person id"`
		Limit rowLimit `json:"limit,omitempty" jsonschema:"max rows (default 100, at most 1000); as many rows as the limit means there may be more"`
	}
	sessionsIn struct {
		Scope
		page
		Person string   `json:"person,omitempty" jsonschema:"only this person's sessions"`
		Limit  rowLimit `json:"limit,omitempty" jsonschema:"max rows (default 100, at most 1000); as many rows as the limit means there may be more"`
	}
	journeyIn struct {
		Site   string `json:"site" jsonschema:"site id from list_sites"`
		Person string `json:"person" jsonschema:"person id from list_visitors"`
	}
	campaignsIn struct {
		Scope
		Limit rowLimit `json:"limit,omitempty" jsonschema:"max rows (default 100, at most 1000); as many rows as the limit means there may be more"`
	}
	eventIn struct {
		Scope
		Name string `json:"name" jsonschema:"event name from list_events"`
	}
	goalIn struct {
		Scope
		ID int64 `json:"id" jsonschema:"goal id from goal_report"`
	}
	funnelIn struct {
		Scope
		ID int64 `json:"id" jsonschema:"funnel id from list_funnels"`
	}
	dropoffIn struct {
		Scope
		page
		ID    int64    `json:"id" jsonschema:"funnel id from list_funnels"`
		Step  int      `json:"step" jsonschema:"1-based step number, at most the funnel's steps; lists people who reached it and did not reach the next"`
		Limit rowLimit `json:"limit,omitempty" jsonschema:"max rows (default 100, at most 1000); as many rows as the limit means there may be more"`
	}
	page struct { // where to go on in a long list
		Offset int `json:"offset,omitempty" jsonschema:"rows to skip (default 0): add the limit to it for the next rows"`
	}
	siteIn struct {
		Site string `json:"site" jsonschema:"site id from list_sites"`
	}
	noteIn struct {
		Site  string `json:"site" jsonschema:"site id from list_sites"`
		TS    int64  `json:"ts,omitempty" jsonschema:"when it happened, unix ms (default now)"`
		Label string `json:"label" jsonschema:"what happened, 1-80 characters"`
		Kind  string `json:"kind,omitempty" jsonschema:"deploy, campaign, press or other (default)"`
	}
)

// goalOut is get_goal: the goal's numbers plus the paths converters took.
type goalOut struct {
	Detail query.GoalDetailResult `json:"detail"`
	Paths  query.PathsReport      `json:"paths"`
}

// New returns the /mcp handler. It is stateless: every POST carries one
// JSON-RPC message and gets a JSON reply.
func New(db *sql.DB, reg *sites.Registry, tz *time.Location, opts ...Option) http.Handler {
	s := &server{db: db, sites: reg, tz: tz, timeout: DefaultReportTimeout}
	for _, o := range opts {
		o(s)
	}
	if s.gate == nil {
		s.gate = query.NewGate(query.DefaultSlots(), query.DefaultWait)
	}
	srv := sdk.NewServer(&sdk.Implementation{Name: "trail", Title: "Trail analytics", Version: "3"}, &sdk.ServerOptions{
		Instructions: "Web analytics for the sites in list_sites. Call list_sites first, then what_changed for a site " +
			"to see what moved; every other tool needs a site id. Ranges use keys like 7d, 30d, mtd or d:2026-11-12, " +
			"and every report compares with the previous period unless cmp is none. Only add_note writes.",
	})
	srv.AddReceivingMiddleware(listsAsText)
	ro := &sdk.ToolAnnotations{ReadOnlyHint: true}

	sdk.AddTool(srv, &sdk.Tool{Name: "list_sites", Description: "List tracked sites (id and domain).", Annotations: ro},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			return nil, s.list(ctx), nil
		})
	report(srv, s, "get_stats", "Headline numbers for a range (visitors, page views, sessions, duration, bounce, conversions, revenue) with the previous period and visitors online now. "+
		"privateVisitors is how many of visitors were counted without a cookie: each is one person on one day, so over several days that part of visitors adds up daily visitors and a returning person counts once per day. "+moneyDoc,
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Stats(db, p) })
	report(srv, s, "get_series", "Time series of one metric, bucketed by hour or day, with the previous period.",
		func(db query.DB, p query.Params, in seriesIn) (any, error) {
			return query.Series(db, p, in.Metric, false)
		})
	report(srv, s, "get_breakdown", "Top values of one dimension (pages, sources, channels, countries, devices, events...) by visitors. A revenueMinor column is in the site's currency: get_stats names it.",
		func(db query.DB, p query.Params, in breakdownIn) (any, error) {
			return query.Breakdown(db, p, in.Dim, "", in.Limit.rows())
		})
	report(srv, s, "list_visitors", "Visitors (people) with first and last seen, visits, location, device and source. A person whose id starts with p_ was counted without a cookie: that id is one person on one day, and the same person is another id the next day.",
		func(db query.DB, p query.Params, in visitorsIn) (any, error) {
			p.Limit, p.Offset = in.Limit.rows(), max(in.Offset, 0)
			rows, _, err := query.Visitors(db, p, in.Q)
			return rows, err
		})
	report(srv, s, "get_sessions", "Sessions with duration, pages, entry and exit, source, goals and revenue (revenueMinor, in the site's currency: get_stats names it).",
		func(db query.DB, p query.Params, in sessionsIn) (any, error) {
			p.Limit, p.Offset = in.Limit.rows(), max(in.Offset, 0)
			rows, _, err := query.Sessions(db, p, in.Person)
			return rows, err
		})
	sdk.AddTool(srv, &sdk.Tool{Name: "get_journey", Description: "One person's visits with the steps in them, oldest first, whatever the range: the first visit and the latest ones, up to 20 visits and 300 steps. skipped counts visits left out before a visit, moreSteps the steps left out of one.", Annotations: ro},
		func(ctx context.Context, _ *sdk.CallToolRequest, in journeyIn) (*sdk.CallToolResult, any, error) {
			if err := s.site(ctx, in.Site); err != nil {
				return nil, nil, err
			}
			if in.Person == "" {
				return nil, nil, errors.New("person is required")
			}
			ctx, done, err := s.reportCtx(ctx, in.Site)
			if err != nil {
				return nil, nil, err
			}
			defer done()
			db := query.Bound(ctx, s.db)
			goals, err := query.ListGoals(db, in.Site)
			if err != nil {
				return wrap[any](nil, stopErr(ctx, s.timeout, err))
			}
			// An assistant's context is far smaller than a browser's memory.
			js, err := query.JourneyPart(db, in.Site, in.Person, goals, query.JourneyLimit{Sessions: 20, Steps: 300, PerVisit: 100})
			return wrap(js, stopErr(ctx, s.timeout, err))
		})
	report(srv, s, "goal_report", "Conversions, converting visitors and conversion rate for each goal, with the previous period.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.GoalReport(db, p) })
	report(srv, s, "get_goal", "One goal in detail: numbers, series, the top 50 first-touch sources and landing pages (sourcesTotal and landingsTotal count all), and the 20 most common paths converters took (rowsTotal counts all). "+
		"privateConverters is how many converters were counted without a cookie: for them first touch is the first visit of the same day, not ever.",
		func(db query.DB, p query.Params, in goalIn) (any, error) {
			d, err := query.GoalDetail(db, p, in.ID)
			if err != nil {
				return nil, err
			}
			paths, err := query.PathsToGoal(db, p, in.ID)
			return goalOut{Detail: d, Paths: paths}, err
		})
	report(srv, s, "get_campaigns", "UTM campaigns with visitors, sessions, bounce, conversion and revenue (revenueMinor, in the site's currency: get_stats names it).",
		func(db query.DB, p query.Params, in campaignsIn) (any, error) {
			p.Limit = in.Limit.rows()
			return query.Campaigns(db, p)
		})
	report(srv, s, "get_ai_referrals", "AI assistants (ChatGPT, Perplexity, Claude...) that sent visitors.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.AIReferrals(db, p) })
	report(srv, s, "list_events", "Custom and outbound events with counts, people and up to 20 of their properties, each with its 3 most common values.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.EventCatalogue(db, p) })
	report(srv, s, "get_event", "One event in detail: counts, series, the 20 most used properties (propsTotal counts all) with their 50 most common values (distinct counts all) and the latest 15 occurrences.",
		func(db query.DB, p query.Params, in eventIn) (any, error) {
			if in.Name == "" {
				return nil, toolError("name is required")
			}
			d, err := query.EventDetail(db, p, in.Name)
			if err == nil && d.Count == 0 {
				err = query.CheckEvent(db, p.Site, in.Name)
			}
			return d, err
		})
	sdk.AddTool(srv, &sdk.Tool{Name: "list_funnels", Description: "The site's funnel definitions.", Annotations: ro},
		func(ctx context.Context, _ *sdk.CallToolRequest, in siteIn) (*sdk.CallToolResult, any, error) {
			if err := s.site(ctx, in.Site); err != nil {
				return nil, nil, err
			}
			ctx, done := s.callCtx(ctx)
			defer done()
			fs, err := query.ListFunnels(query.Bound(ctx, s.db), in.Site)
			return wrap(fs, stopErr(ctx, s.timeout, err))
		})
	report(srv, s, "get_funnel", "Run a funnel: people reaching each step, conversion from start and from the previous step, and the biggest drop. "+
		"privateStarted is how many starters were counted without a cookie: they can reach a later step only on the day they started, whatever the funnel's window.",
		func(db query.DB, p query.Params, in funnelIn) (any, error) { return query.FunnelReport(db, p, in.ID) })
	report(srv, s, "get_funnel_dropoff", "People who reached a funnel step and did not reach the next one.",
		func(db query.DB, p query.Params, in dropoffIn) (any, error) {
			p.Limit, p.Offset = in.Limit.rows(), max(in.Offset, 0)
			rows, _, err := query.FunnelDropoff(db, p, in.ID, in.Step)
			return rows, err
		})
	report(srv, s, "get_revenue", "Revenue reported by the site (Purchase events): net, purchases, refunds, buyers, average order, series and the latest 100 purchases and refunds, in the site's currency (currency). A refund is a Purchase with a negative amount: it lowers the net, and is not in purchases, buyers or the average order. Purchases in other currencies are counted in otherCurrencyPurchases and not added. "+
		"Revenue is credited to the buyer's first source; privatePurchases is how many purchases were made by visitors counted without a cookie, which are credited to the first source of the same day (often Direct).",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Revenue(db, p) })
	report(srv, s, "get_heatmap", "Visitors by weekday and hour, with the busiest hours: always the four weeks up to the end of the range, without a comparison.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Heatmap(db, p) })
	report(srv, s, "get_live", "What is happening right now: active visitors, countries, sources, pages and the latest events of the last five minutes, whatever the range, cmp and actor say.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Live(db, p) })
	report(srv, s, "what_changed", "The few biggest changes against the comparison period (busy days, sources gained or lost, rate changes). A good first call after list_sites.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Changes(db, p) })
	report(srv, s, "get_crawlers", "AI crawler requests from server logs, by category, provider, crawler and page (the top 50; pagesTotal counts all). "+
		"Includes the verified share where crawlers publish IP lists. "+dailyDoc,
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Crawlers(db, p) })
	report(srv, s, "get_ai_visibility", "The AI visibility funnel: crawled, fetched for an answer, cited (no public source), "+
		"visited from AI assistants and converted, by provider and page (the top 50; pagesTotal counts all). "+dailyDoc,
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.AIVisibility(db, p) })
	report(srv, s, "get_agents", "AI browsing agents that ran the site's script: sessions, verified or claimed, the top 50 pages (pagesTotal counts all) and the latest 50 sessions. The report covers the whole site: filters do not apply, and ignoredFilters lists the ones that were sent.",
		func(db query.DB, p query.Params, _ Scope) (any, error) { return query.Agents(db, p) })
	lookup(srv, s, "list_notes", "Chart notes (deploys, campaigns, press) in the range, oldest first: at most the newest 1000.",
		func(_ query.DB, p query.Params, _ Scope) (any, error) {
			rows, _, err := meta.ListNotes(s.db, p.Site, p.From, p.To)
			return rows, err
		})

	sdk.AddTool(srv, &sdk.Tool{Name: "add_note", Description: "Add a chart note (a deploy, campaign or press mention). Needs a notes or write token.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: false}},
		func(ctx context.Context, _ *sdk.CallToolRequest, in noteIn) (*sdk.CallToolResult, any, error) {
			if err := s.site(ctx, in.Site); err != nil {
				return nil, nil, err
			}
			if t, ok := auth.TokenFrom(ctx); !ok || (t.Scope != meta.ScopeNotes && t.Scope != meta.ScopeWrite) {
				return nil, nil, errors.New("add_note needs a token with the notes or write scope")
			}
			if in.TS == 0 {
				in.TS = now().UnixMilli()
			}
			n, err := meta.AddNote(s.db, meta.Note{Site: in.Site, TS: in.TS, Label: in.Label, Kind: in.Kind})
			if errors.Is(err, meta.ErrInvalid) {
				return nil, nil, err
			}
			return wrap(n, err)
		})

	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, &sdk.StreamableHTTPOptions{
		Stateless:           true,
		JSONResponse:        true,
		MaxRequestBodyBytes: maxBody,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && isBatch(w, r) {
			http.Error(w, "send one JSON-RPC message in each POST: batches are not supported", http.StatusBadRequest)
			return
		}
		// Clients that only send Accept: application/json still get JSON back.
		if r.Method == http.MethodPost && !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			r.Header.Set("Accept", "application/json, text/event-stream")
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), httpCallKey{}, httpCall{r.Context(), w})))
	})
}

// anyJSON is the first protocol version whose structuredContent may be any JSON value. The two
// versions before it that have the field define it as an object.
const anyJSON = "2026-07-28"

// listsAsText leaves a list out of structuredContent for a client that names a protocol version
// before anyJSON: the official clients of those versions refuse the whole answer over it. The list
// is in the text content, as always. A caller that names no version (a script) keeps both.
func listsAsText(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		res, err := next(ctx, method, req)
		if out, ok := res.(*sdk.CallToolResult); ok && out != nil && err == nil {
			version := ""
			if x := req.GetExtra(); x != nil {
				version = x.Header.Get("MCP-Protocol-Version")
			}
			if b, _ := out.StructuredContent.(json.RawMessage); version != "" && version < anyJSON && len(b) > 0 && b[0] != '{' {
				out.StructuredContent = nil
			}
		}
		return res, err
	}
}

// isBatch reports whether the body of r is a JSON array. A batch would run any number of reports
// for one unit of the token's rate limit; protocol versions since 2025-06-18 do not have them. The
// body stays readable from its first byte that is not white space.
func isBatch(w http.ResponseWriter, r *http.Request) bool {
	body := http.MaxBytesReader(w, r.Body, maxBody)
	br := bufio.NewReader(body)
	r.Body = struct {
		io.Reader
		io.Closer
	}{br, body}
	for {
		c, err := br.ReadByte()
		if err != nil {
			return false // the SDK reads the same error and answers it
		}
		if !strings.ContainsRune(" \t\r\n", rune(c)) {
			_ = br.UnreadByte()
			return c == '['
		}
	}
}

// scoped is any tool input that carries the common Scope.
type scoped interface{ scope() Scope }

func (s Scope) scope() Scope { return s }

// report registers a read-only report tool: it resolves the Scope into
// Params, then runs fn. fn's database stops its statements when the call's
// context ends, so a tool does not go on working for a client that has gone.
func report[In scoped](srv *sdk.Server, s *server, name, desc string, fn func(query.DB, query.Params, In) (any, error)) {
	addTool(srv, s, name, desc, s.reportCtx, fn)
}

// lookup is report for a read so small that it need not wait for a turn.
func lookup[In scoped](srv *sdk.Server, s *server, name, desc string, fn func(query.DB, query.Params, In) (any, error)) {
	addTool(srv, s, name, desc, func(ctx context.Context, _ string) (context.Context, context.CancelFunc, error) {
		ctx, done := s.callCtx(ctx)
		return ctx, done, nil
	}, fn)
}

func addTool[In scoped](srv *sdk.Server, s *server, name, desc string, begin func(ctx context.Context, site string) (context.Context, context.CancelFunc, error),
	fn func(query.DB, query.Params, In) (any, error)) {
	sdk.AddTool(srv, &sdk.Tool{Name: name, Description: desc, Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
			pctx, pdone := s.callCtx(ctx)
			p, err := s.params(pctx, in.scope()) // may read when the site's data starts
			pdone()
			if err != nil {
				return nil, nil, err
			}
			ctx, done, err := begin(ctx, p.Site)
			if err != nil {
				return nil, nil, err
			}
			defer done()
			return wrap(stopped(ctx, s.timeout, fn)(query.Bound(ctx, s.db), p, in))
		})
}

// httpCall is the HTTP request that carries a tool call: its context, and where the answer goes.
type httpCall struct {
	ctx context.Context
	w   http.ResponseWriter
}

type httpCallKey struct{}

// untilGone returns ctx, ended as well when the HTTP request that carries the call ends. The SDK
// hands tools a context detached from the request (a session could be resumed); this endpoint is
// stateless and answers in the response body, so once the request is gone the answer has nowhere
// to go and the report should stop.
func untilGone(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if call, ok := ctx.Value(httpCallKey{}).(httpCall); ok {
		if call.ctx.Err() != nil { // AfterFunc would cancel from a goroutine, a moment later
			cancel()
		}
		stop := context.AfterFunc(call.ctx, cancel)
		return ctx, func() { stop(); cancel() }
	}
	return ctx, cancel
}

// callCtx is a tool call's context: it ends with the HTTP request, and after s.timeout. An
// answer that takes longer than the HTTP server's write timeout is never sent, so the tool stops
// and says why instead.
func (s *server) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, gone := untilGone(ctx)
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	return ctx, func() { cancel(); gone() }
}

// reportCtx waits for the report's turn (reports run a few at a time, s.gate) and returns its
// callCtx: the time in the queue is not the report's. done gives the turn back. A call that gets
// no turn returns the error to answer with.
func (s *server) reportCtx(ctx context.Context, site string) (_ context.Context, done context.CancelFunc, err error) {
	t, _ := auth.TokenFrom(ctx)
	wait, gone := untilGone(ctx)
	defer gone()
	leave, err := s.gate.Enter(wait, site, "token "+t.ID, func() {
		// The server's write timeout counts from the moment the request arrived.
		if call, ok := ctx.Value(httpCallKey{}).(httpCall); ok {
			_ = http.NewResponseController(call.w).SetWriteDeadline(time.Now().Add(s.gate.Wait() + s.timeout + sendTime))
		}
	})
	if errors.Is(err, query.ErrBusy) {
		log.Printf("mcp: no turn after %v, the server is busy with other reports", s.gate.Wait())
		return nil, nil, toolError(fmt.Sprintf("the server is busy with other reports, and this one did not get its turn within %v; try again in a moment", s.gate.Wait()))
	}
	if err != nil {
		return nil, nil, errStopped
	}
	ctx, cancel := s.callCtx(ctx)
	return ctx, func() { leave(); cancel() }, nil
}

// stopped wraps a report so that one cut short answers an error the model can act on, with no
// "query failed" line in the log: nothing failed. A report that ran out of time says so; one
// whose caller went away has nobody to tell.
func stopped[In any](ctx context.Context, limit time.Duration, fn func(query.DB, query.Params, In) (any, error)) func(query.DB, query.Params, In) (any, error) {
	return func(db query.DB, p query.Params, in In) (any, error) {
		v, err := fn(db, p, in)
		return v, stopErr(ctx, limit, err)
	}
}

// stopErr turns the error of a report stopped with ctx into errStopped or a "took longer"
// error; any other error (and nil) is returned as it is.
func stopErr(ctx context.Context, limit time.Duration, err error) error {
	switch {
	case err == nil || !query.Stopped(err) || ctx.Err() == nil:
		return err
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		log.Printf("mcp: report stopped after %v", limit)
		return toolError(fmt.Sprintf("the report took longer than %v and was stopped; ask for a shorter range or fewer filters, or try again when the server is less busy", limit))
	}
	return errStopped
}

// toolError is an error whose text is written for the model and goes to it as it is.
type toolError string

func (e toolError) Error() string { return string(e) }

// errStopped answers a tool call whose context ended while the report ran.
const errStopped = toolError("the call was cancelled before the report finished")

// rowLimit is a limit argument. It reads any number: one that no int holds is above the most rows
// too, and not an error about Go types.
type rowLimit int

func (l *rowLimit) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseFloat(string(b), 64)
	if string(b) == "null" {
		n, err = 0, nil
	}
	if (err != nil && !errors.Is(err, strconv.ErrRange)) || n < 0 {
		return errors.New("limit must be a whole number from 1 to 1000")
	}
	*l = rowLimit(min(n, 1000))
	return nil
}

// rows is the number of rows to return: 100 when no limit was given.
func (l rowLimit) rows() int {
	if l == 0 {
		return 100
	}
	return int(l)
}

// list returns the sites the caller may see (a site-bound token sees one).
func (s *server) list(ctx context.Context) []site {
	t, scoped := auth.TokenFrom(ctx)
	out := []site{}
	for _, x := range s.sites.List() {
		if scoped && t.Site != "" && t.Site != x.ID {
			continue
		}
		out = append(out, site{ID: x.ID, Domain: x.Domain})
	}
	return out
}

func (s *server) site(ctx context.Context, id string) error {
	// First, or the answer tells the token's holder which other sites there are.
	if t, ok := auth.TokenFrom(ctx); ok && t.Site != "" && id != "" && t.Site != id {
		return fmt.Errorf("token is limited to site %s", t.Site)
	}
	if _, ok := s.sites.Get(id); !ok {
		return fmt.Errorf("unknown site %q; call list_sites", id)
	}
	return nil
}

// userErrs are query errors whose text is safe and useful to the model.
var userErrs = []error{query.ErrBadRequest, query.ErrBadDim, query.ErrBadMetric, query.ErrNotFound, query.ErrGoalNotFound, query.ErrNeedSite, query.ErrNotImplemented}

// wrap adapts a query result to a tool result. A query error becomes a tool
// error (isError:true); a nil slice becomes [] so clients never see null.
func wrap[T any](v T, err error) (*sdk.CallToolResult, any, error) {
	if err != nil {
		var te toolError
		if errors.As(err, &te) {
			return nil, nil, err
		}
		for _, e := range userErrs {
			if errors.Is(err, e) {
				return nil, nil, err
			}
		}
		log.Printf("mcp: query: %v", err)
		return nil, nil, errors.New("query failed")
	}
	b, _ := json.Marshal(v)
	if string(b) == "null" {
		return nil, []any{}, nil
	}
	return nil, v, nil
}

func (s *server) params(ctx context.Context, in Scope) (query.Params, error) {
	p := query.Params{Site: in.Site, Env: in.Env, TZ: s.tz, Filters: in.Filters, Now: now(), Limit: 100}
	if err := s.site(ctx, in.Site); err != nil {
		return p, err
	}
	switch p.Env {
	case "":
		p.Env = "production"
	case "production", "preview", "development", "all":
	default:
		return p, fmt.Errorf("bad env %q", in.Env)
	}
	switch in.Actor {
	case "", query.ActorHuman, query.ActorAll:
		p.Actor = in.Actor
	default:
		return p, fmt.Errorf("bad actor %q: want human or all", in.Actor)
	}
	if p.Filters == nil {
		p.Filters = map[string]string{}
	}
	if err := p.CheckFilters(); err != nil {
		return p, err
	}
	if in.TZ != "" {
		loc, err := query.LoadZone(in.TZ)
		if err != nil {
			return p, err
		}
		p.TZ = loc
	}
	cmp := in.Cmp
	if cmp == "" {
		cmp = "prev"
	}
	key := "30d"
	var exactFrom, exactTo int64
	switch r := in.Range.(type) {
	case nil:
	case string:
		if r == "" {
			return p, fmt.Errorf("bad range: want %s, or {from,to} in unix ms", query.RangeKeys)
		}
		key = r
		if r == "24h" {
			exactTo, exactFrom = p.Now.UnixMilli(), p.Now.Add(-24*time.Hour).UnixMilli()
		}
	case map[string]any:
		from, ok1 := r["from"].(float64)
		to, ok2 := r["to"].(float64)
		if !ok1 || !ok2 || len(r) != 2 {
			return p, errors.New("bad range: want {from,to} in unix ms")
		}
		const top = 1 << 62 // a float past int64 has no defined conversion
		exactFrom, exactTo = int64(max(min(from, top), -1)), int64(max(min(to, top), -1))
		if err := query.CheckExact(exactFrom, exactTo, p.Now); err != nil {
			return p, err
		}
	default:
		return p, errors.New("bad range: want a range key or {from,to}")
	}
	dataStart, err := query.DataStart(query.Bound(ctx, s.db), in.Site)
	if err != nil {
		if !query.Stopped(err) {
			log.Printf("mcp: data start: %v", err) // same fallback as the API: no clamp
		}
		dataStart = 0
	}
	var win query.Window
	if exactTo != 0 {
		win = query.ExactWindow(exactFrom, exactTo, cmp, p.Now, p.TZ, dataStart)
	} else {
		var err error
		if win, err = query.ResolveWindow(key, cmp, p.Now, p.TZ, dataStart); err != nil {
			return p, fmt.Errorf("bad range or cmp: %w", err)
		}
	}
	if err := win.Refused(); err != nil {
		return p, err
	}
	p.Win, p.From, p.To = win, win.From, win.To
	return p, nil
}
